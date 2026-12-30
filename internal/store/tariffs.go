package store

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/proilyxa/prodashboard/internal/settings"
)

type Tariff struct {
	ID        int64     `json:"id"`
	EnteredAt time.Time `json:"entered_at"`
	settings.Tariff
}

type RepriceFunc func(at time.Time) (price float64, currency string)

var (
	ErrTariffNotFound = errors.New("tariff not found")
	ErrLastTariff     = errors.New("the only tariff cannot be deleted")
)

const tariffSchema = `
CREATE TABLE IF NOT EXISTS tariffs (
	id          INTEGER PRIMARY KEY,
	entered_at  INTEGER NOT NULL,
	currency    TEXT    NOT NULL DEFAULT '',
	price_day   REAL    NOT NULL DEFAULT 0,
	two_zone    INTEGER NOT NULL DEFAULT 0,
	price_night REAL    NOT NULL DEFAULT 0,
	night_start TEXT    NOT NULL DEFAULT '',
	night_end   TEXT    NOT NULL DEFAULT ''
);
`

const insertTariffSQL = `INSERT INTO tariffs(entered_at, currency, price_day, two_zone, price_night, night_start, night_end)
	VALUES(?,?,?,?,?,?,?)`

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertTariff(e execer, t settings.Tariff, at time.Time) (int64, error) {
	res, err := e.Exec(insertTariffSQL, at.UnixNano(), t.Currency, t.PriceDay, t.TwoZone, t.PriceNight, t.NightStart, t.NightEnd)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) Tariffs() ([]Tariff, error) {
	rows, err := s.db.Query(`SELECT id, entered_at, currency, price_day, two_zone, price_night, night_start, night_end
		FROM tariffs ORDER BY entered_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tariff{}
	for rows.Next() {
		var t Tariff
		var at int64
		if err := rows.Scan(&t.ID, &at, &t.Currency, &t.PriceDay, &t.TwoZone, &t.PriceNight, &t.NightStart, &t.NightEnd); err != nil {
			return nil, err
		}
		t.EnteredAt = time.Unix(0, at).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) AddTariff(t Tariff) (Tariff, error) {
	id, err := insertTariff(s.db, t.Tariff, t.EnteredAt)
	t.ID = id
	return t, err
}

func (s *Store) SeedTariff(t settings.Tariff, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tariffs`).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if _, err := insertTariff(tx, t, at); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

const saveSettingsSQL = `INSERT INTO settings(id, data) VALUES(1, ?)
	ON CONFLICT(id) DO UPDATE SET data = excluded.data`

func (s *Store) SaveSettingsWithTariff(data []byte, t settings.Tariff, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(saveSettingsSQL, string(data)); err != nil {
		return err
	}
	if _, err := insertTariff(tx, t, at); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) LatestClosedMonth() (string, bool, error) {
	var m sql.NullString
	if err := s.db.QueryRow(`SELECT MAX(month) FROM energy_monthly`).Scan(&m); err != nil {
		return "", false, err
	}
	return m.String, m.Valid, nil
}

type hourlyRow struct {
	hour int64
	EnergyRow
}

// Closed months are never repriced; only hours starting at openFrom or later change.
func (s *Store) DeleteTariffAndReprice(id int64, reprice RepriceFunc, openFrom, now time.Time, settingsData []byte) (hours int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	from, to, err := tariffWindow(tx, id, now)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM tariffs WHERE id = ?`, id); err != nil {
		return 0, err
	}
	if settingsData != nil {
		if _, err := tx.Exec(saveSettingsSQL, string(settingsData)); err != nil {
			return 0, err
		}
	}
	if !openFrom.IsZero() && from.Before(openFrom) {
		from = openFrom
	}
	if from.Before(to) {
		if hours, err = repriceHours(tx, from, to, openFrom, now, reprice); err != nil {
			return 0, err
		}
	}
	return hours, tx.Commit()
}

func tariffWindow(tx *sql.Tx, id int64, now time.Time) (from, to time.Time, err error) {
	rows, err := tx.Query(`SELECT id, entered_at FROM tariffs ORDER BY entered_at, id`)
	if err != nil {
		return from, to, err
	}
	defer rows.Close()
	n, found, hasNext := 0, false, false
	to = now
	for rows.Next() {
		var rid, at int64
		if err := rows.Scan(&rid, &at); err != nil {
			return from, to, err
		}
		n++
		switch {
		case rid == id:
			found = true
			if n > 1 {
				from = time.Unix(0, at)
			}
		case found && !hasNext:
			hasNext, to = true, time.Unix(0, at)
		}
	}
	if err := rows.Err(); err != nil {
		return from, to, err
	}
	if !found {
		return from, to, ErrTariffNotFound
	}
	if n == 1 {
		return from, to, ErrLastTariff
	}
	return from, to, nil
}

type hourSegment struct {
	share    float64
	price    float64
	currency string
}

type hourPlan struct {
	segs    []hourSegment
	counter float64
}

func repriceHours(tx *sql.Tx, from, to, openFrom, now time.Time, reprice RepriceFunc) (int, error) {
	lo := from.Add(-time.Hour).Unix()
	if !openFrom.IsZero() && openFrom.Unix() > lo {
		lo = openFrom.Unix() - 1
	}
	rows, err := tx.Query(`SELECT hour, component, currency, wh, cost FROM energy_hourly
		WHERE hour > ? AND hour < ? ORDER BY hour, component, currency`, lo, to.Unix())
	if err != nil {
		return 0, err
	}
	var all []hourlyRow
	for rows.Next() {
		var r hourlyRow
		if err := rows.Scan(&r.hour, &r.Component, &r.Currency, &r.Wh, &r.Cost); err != nil {
			rows.Close()
			return 0, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	bounds, err := tariffBounds(tx)
	if err != nil {
		return 0, err
	}
	resetAt, counting, err := counterResetAt(tx)
	if err != nil {
		return 0, err
	}
	counterDelta := map[[2]string]EnergyRow{}
	plans := map[int64]*hourPlan{}

	for i := 0; i < len(all); {
		j := i
		for j < len(all) && all[j].hour == all[i].hour && all[j].Component == all[i].Component {
			j++
		}
		group := all[i:j]
		i = j

		hour := group[0].hour
		plan, ok := plans[hour]
		if !ok {
			if plan, err = planHour(tx, time.Unix(hour, 0), from, to, now, bounds, resetAt, counting, reprice); err != nil {
				return 0, err
			}
			plans[hour] = plan
		}
		if plan == nil {
			continue
		}

		comp := group[0].Component
		prev := map[string]EnergyRow{}
		var wh float64
		for _, r := range group {
			wh += r.Wh
			k := prev[r.Currency]
			k.Wh += r.Wh
			k.Cost += r.Cost
			prev[r.Currency] = k
		}
		next := map[string]EnergyRow{}
		for _, sg := range plan.segs {
			k := next[sg.currency]
			k.Wh += wh * sg.share
			if sg.currency != "" {
				k.Cost += wh * sg.share / 1000 * sg.price
			}
			next[sg.currency] = k
		}

		if _, err := tx.Exec(`DELETE FROM energy_hourly WHERE hour = ? AND component = ?`, hour, comp); err != nil {
			return 0, err
		}
		for c, r := range next {
			if r.Wh == 0 && r.Cost == 0 {
				continue
			}
			if _, err := tx.Exec(addHourlySQL, hour, comp, c, r.Wh, r.Cost); err != nil {
				return 0, err
			}
		}

		if plan.counter <= 0 {
			continue
		}
		for c := range unionKeys(prev, next) {
			d := counterDelta[[2]string{comp, c}]
			d.Wh += (next[c].Wh - prev[c].Wh) * plan.counter
			d.Cost += (next[c].Cost - prev[c].Cost) * plan.counter
			counterDelta[[2]string{comp, c}] = d
		}
	}

	for key, d := range counterDelta {
		if err := addCounterClamped(tx, key[0], key[1], d.Wh, d.Cost); err != nil {
			return 0, err
		}
	}
	touched := 0
	for _, p := range plans {
		if p != nil {
			touched++
		}
	}
	return touched, nil
}

func planHour(tx *sql.Tx, h, from, to, now time.Time, bounds []time.Time, resetAt time.Time, counting bool, reprice RepriceFunc) (*hourPlan, error) {
	end := h.Add(time.Hour)
	if now.Before(end) {
		end = now
	}
	a, b := maxTime(h, from), minTime(end, to)
	if !end.After(h) || !b.After(a) {
		return nil, nil
	}
	cuts := []time.Time{h, a, b, end}
	for _, t := range bounds {
		if t.After(h) && t.Before(end) {
			cuts = append(cuts, t)
		}
	}
	slices.SortFunc(cuts, func(x, y time.Time) int { return x.Compare(y) })
	cuts = slices.CompactFunc(cuts, func(x, y time.Time) bool { return x.Equal(y) })

	plan := &hourPlan{}
	var in float64
	for k := 0; k+1 < len(cuts); k++ {
		p, q := cuts[k], cuts[k+1]
		f, err := windowShare(tx, h, end, p, q)
		if err != nil {
			return nil, err
		}
		if !p.Before(a) && !q.After(b) {
			in += f
		}
		if f <= 0 {
			continue
		}
		price, cur := reprice(p.Add(q.Sub(p) / 2))
		plan.segs = append(plan.segs, hourSegment{share: f, price: price, currency: cur})
	}
	if in <= 0 {
		return nil, nil
	}
	if counting {
		switch ca := maxTime(a, resetAt); {
		case !ca.After(a):
			plan.counter = 1
		case b.After(ca):
			f, err := windowShare(tx, h, end, ca, b)
			if err != nil {
				return nil, err
			}
			plan.counter = min(f/in, 1)
		}
	}
	return plan, nil
}

func tariffBounds(tx *sql.Tx) ([]time.Time, error) {
	rows, err := tx.Query(`SELECT entered_at FROM tariffs ORDER BY entered_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		out = append(out, time.Unix(0, at))
	}
	return out, rows.Err()
}

func unionKeys(a, b map[string]EnergyRow) map[string]struct{} {
	out := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		out[k] = struct{}{}
	}
	for k := range b {
		out[k] = struct{}{}
	}
	return out
}

func windowShare(tx *sql.Tx, h, end, a, b time.Time) (float64, error) {
	clock := float64(b.Sub(a)) / float64(end.Sub(h))
	if !a.After(h) && !b.Before(end) {
		return 1, nil
	}
	for _, q := range []string{
		`SELECT SUM(CASE WHEN ts >= ? AND ts < ? THEN total_watts END), SUM(total_watts)
			FROM samples WHERE ts >= ? AND ts < ? AND total_watts IS NOT NULL`,
		`SELECT SUM(CASE WHEN ts >= ? AND ts < ? THEN total_watts_avg * n END), SUM(total_watts_avg * n)
			FROM samples_1m WHERE ts >= ? AND ts < ? AND total_watts_avg IS NOT NULL`,
	} {
		var in, all sql.NullFloat64
		if err := tx.QueryRow(q, a.UnixNano(), b.UnixNano(), h.UnixNano(), end.UnixNano()).Scan(&in, &all); err != nil {
			return 0, err
		}
		if all.Valid && all.Float64 > 0 {
			return min(max(in.Float64/all.Float64, 0), 1), nil
		}
	}
	return clock, nil
}

func counterResetAt(tx *sql.Tx) (time.Time, bool, error) {
	var at int64
	err := tx.QueryRow(`SELECT reset_at FROM energy_counter_meta WHERE id = 1`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(0, at), true, nil
}

func addCounterClamped(tx *sql.Tx, comp, cur string, wh, cost float64) error {
	res, err := tx.Exec(`UPDATE energy_counter SET wh = MAX(0, wh + ?), cost = MAX(0, cost + ?)
		WHERE component = ? AND currency = ?`, wh, cost, comp, cur)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	if wh <= 0 && cost <= 0 {
		return nil
	}
	_, err = tx.Exec(`INSERT INTO energy_counter(component, currency, wh, cost) VALUES(?,?,?,?)`,
		comp, cur, max(wh, 0), max(cost, 0))
	return err
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
