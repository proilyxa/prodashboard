package store

import (
	"database/sql"
	"errors"
	"time"
)

type EnergyRow struct {
	Component string
	Currency  string
	Wh        float64
	Cost      float64
}

type EnergyHour struct {
	Hour time.Time
	Rows []EnergyRow
}

type MonthRow struct {
	Month    string
	ClosedAt time.Time
	Partial  bool
	Rows     []EnergyRow
}

type CounterState struct {
	ResetAt time.Time
	Rows    []EnergyRow
}

const energySchema = `
CREATE TABLE IF NOT EXISTS energy_monthly (
	month     TEXT    NOT NULL,
	component TEXT    NOT NULL,
	currency  TEXT    NOT NULL,
	wh        REAL    NOT NULL DEFAULT 0,
	cost      REAL    NOT NULL DEFAULT 0,
	closed_at INTEGER NOT NULL,
	PRIMARY KEY (month, component, currency)
);
CREATE TABLE IF NOT EXISTS energy_counter (
	component TEXT NOT NULL,
	currency  TEXT NOT NULL,
	wh        REAL NOT NULL DEFAULT 0,
	cost      REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (component, currency)
);
CREATE TABLE IF NOT EXISTS energy_counter_meta (
	id       INTEGER PRIMARY KEY CHECK (id = 1),
	reset_at INTEGER NOT NULL
);
`

var energyMigrations = []string{
	`ALTER TABLE energy_monthly ADD COLUMN partial INTEGER NOT NULL DEFAULT 0`,
}

const (
	addHourlySQL = `INSERT INTO energy_hourly(hour, component, currency, wh, cost) VALUES(?,?,?,?,?)
		ON CONFLICT(hour, component, currency) DO UPDATE SET wh = wh + excluded.wh, cost = cost + excluded.cost`
	addCounterSQL = `INSERT INTO energy_counter(component, currency, wh, cost) VALUES(?,?,?,?)
		ON CONFLICT(component, currency) DO UPDATE SET wh = wh + excluded.wh, cost = cost + excluded.cost`
)

func (s *Store) AddEnergy(hour time.Time, rows []EnergyRow, counter bool) error {
	return s.AddEnergyHours([]EnergyHour{{Hour: hour, Rows: rows}}, counter)
}

func (s *Store) AddEnergyHours(hours []EnergyHour, counter bool) error {
	n := 0
	for _, h := range hours {
		n += len(h.Rows)
	}
	if n == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, hr := range hours {
		h := hr.Hour.Unix()
		for _, r := range hr.Rows {
			if _, err := tx.Exec(addHourlySQL, h, r.Component, r.Currency, r.Wh, r.Cost); err != nil {
				return err
			}
			if counter {
				if _, err := tx.Exec(addCounterSQL, r.Component, r.Currency, r.Wh, r.Cost); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

func (s *Store) EnergyBetween(from, to time.Time) ([]EnergyRow, error) {
	return queryRows(s.db, `SELECT component, currency, SUM(wh), SUM(cost) FROM energy_hourly
		WHERE hour >= ? AND hour < ? GROUP BY component, currency ORDER BY component, currency`,
		from.Unix(), to.Unix())
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func queryRows(q querier, query string, args ...any) ([]EnergyRow, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnergyRow
	for rows.Next() {
		var r EnergyRow
		if err := rows.Scan(&r.Component, &r.Currency, &r.Wh, &r.Cost); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) MonthClosed(month string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM energy_monthly WHERE month = ?`, month).Scan(&n)
	return n > 0, err
}

func (s *Store) CloseMonth(month string, rows []EnergyRow, at time.Time, partial bool) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM energy_monthly WHERE month = ?`, month).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT INTO energy_monthly(month, component, currency, wh, cost, closed_at, partial)
			VALUES(?,?,?,?,?,?,?)`, month, r.Component, r.Currency, r.Wh, r.Cost, at.Unix(), partial); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Months() ([]MonthRow, error) {
	rows, err := s.db.Query(`SELECT month, closed_at, partial, component, currency, wh, cost FROM energy_monthly
		ORDER BY month DESC, component, currency`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MonthRow
	for rows.Next() {
		var month string
		var at int64
		var partial bool
		var r EnergyRow
		if err := rows.Scan(&month, &at, &partial, &r.Component, &r.Currency, &r.Wh, &r.Cost); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Month != month {
			out = append(out, MonthRow{Month: month, ClosedAt: time.Unix(at, 0).UTC(), Partial: partial})
		}
		last := &out[len(out)-1]
		last.Rows = append(last.Rows, r)
	}
	return out, rows.Err()
}

func (s *Store) Counter() (CounterState, error) {
	var c CounterState
	var at sql.NullInt64
	err := s.db.QueryRow(`SELECT reset_at FROM energy_counter_meta WHERE id = 1`).Scan(&at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	if at.Valid {
		c.ResetAt = time.Unix(0, at.Int64).UTC()
	}
	c.Rows, err = queryRows(s.db, `SELECT component, currency, wh, cost FROM energy_counter ORDER BY component, currency`)
	return c, err
}

func (s *Store) ResetCounter(at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM energy_counter`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO energy_counter_meta(id, reset_at) VALUES(1, ?)
		ON CONFLICT(id) DO UPDATE SET reset_at = excluded.reset_at`, at.UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) EarliestEnergyHour() (time.Time, bool, error) {
	return s.minHour(`SELECT MIN(hour) FROM energy_hourly`)
}

func (s *Store) FirstEnergyHour(from, to time.Time) (time.Time, bool, error) {
	return s.minHour(`SELECT MIN(hour) FROM energy_hourly WHERE hour >= ? AND hour < ?`, from.Unix(), to.Unix())
}

func (s *Store) minHour(query string, args ...any) (time.Time, bool, error) {
	var h sql.NullInt64
	if err := s.db.QueryRow(query, args...).Scan(&h); err != nil {
		return time.Time{}, false, err
	}
	if !h.Valid {
		return time.Time{}, false, nil
	}
	return time.Unix(h.Int64, 0).UTC(), true, nil
}

func (s *Store) BackfillEnergy(hours []EnergyHour) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM (SELECT 1 FROM energy_hourly LIMIT 1)`).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	for _, h := range hours {
		for _, r := range h.Rows {
			if _, err := tx.Exec(addHourlySQL, h.Hour.Unix(), r.Component, r.Currency, r.Wh, r.Cost); err != nil {
				return false, err
			}
		}
	}
	return true, tx.Commit()
}

func (s *Store) ScanCPUWatts(fn func(at time.Time, w float64)) error {
	rows, err := s.db.Query(`SELECT ts, cpu_watts FROM samples WHERE cpu_watts IS NOT NULL ORDER BY ts`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ts int64
		var w float64
		if err := rows.Scan(&ts, &w); err != nil {
			return err
		}
		fn(time.Unix(0, ts).UTC(), w)
	}
	return rows.Err()
}
