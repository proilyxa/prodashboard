package energy

import (
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type Store interface {
	AddEnergyHours(hours []store.EnergyHour, counter bool) error
	EnergyBetween(from, to time.Time) ([]store.EnergyRow, error)
	MonthClosed(month string) (bool, error)
	CloseMonth(month string, rows []store.EnergyRow, at time.Time, partial bool) error
	Months() ([]store.MonthRow, error)
	Counter() (store.CounterState, error)
	ResetCounter(at time.Time) error
	EarliestEnergyHour() (time.Time, bool, error)
	FirstEnergyHour(from, to time.Time) (time.Time, bool, error)
	BackfillEnergy(hours []store.EnergyHour) (bool, error)
	Tariffs() ([]store.Tariff, error)
	SeedTariff(t settings.Tariff, at time.Time) (bool, error)
	LatestClosedMonth() (string, bool, error)
	DeleteTariffAndReprice(id int64, reprice store.RepriceFunc, openFrom, now time.Time, settingsData []byte) (int, error)
}

type TariffApplier func(fn func(cur settings.Settings, set settings.TariffSetter) error) error

type HistoryReader interface {
	ScanCPUWatts(fn func(at time.Time, w float64)) error
}

type ComponentTotal = metrics.EnergyComponent

type Totals struct {
	Wh         float64            `json:"wh"`
	Cost       map[string]float64 `json:"cost"`
	Components []ComponentTotal   `json:"components"`
}

type Summary struct {
	Today     Totals `json:"today"`
	Yesterday Totals `json:"yesterday"`
	ThisMonth Totals `json:"this_month"`
	LastMonth Totals `json:"last_month"`
}

type MonthView struct {
	Month    string     `json:"month"`
	Closed   bool       `json:"closed"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	Partial  bool       `json:"partial"`
	Totals
}

func HasTariff(e settings.Energy) bool {
	return e.PriceDay > 0 || (e.TwoZone && e.PriceNight > 0)
}

func PricePerKWh(e settings.Energy, t time.Time, loc *time.Location) float64 {
	if !HasTariff(e) {
		return 0
	}
	if e.TwoZone && isNight(e, t, loc) {
		return e.PriceNight
	}
	return e.PriceDay
}

func isNight(e settings.Energy, t time.Time, loc *time.Location) bool {
	start, ok1 := minuteOfDay(e.NightStart)
	end, ok2 := minuteOfDay(e.NightEnd)
	if !ok1 || !ok2 || start == end {
		return false
	}
	lt := t.In(loc)
	m := lt.Hour()*60 + lt.Minute()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end
}

func minuteOfDay(hhmm string) (int, bool) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func hourStart(t time.Time, loc *time.Location) time.Time {
	_, off := t.In(loc).Zone()
	local := t.Unix() + int64(off)
	return time.Unix(local-mod(local, 3600)-int64(off), 0).In(loc)
}

func mod(a, b int64) int64 { return ((a % b) + b) % b }

func dayStart(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func monthStart(t time.Time, loc *time.Location) time.Time {
	y, m, _ := t.In(loc).Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, loc)
}

const (
	gapIntervals = 3
	// A tick started in the last seconds of a month still has to land in its hour.
	closeGrace   = 5 * time.Minute
	partialAfter = 24 * time.Hour
)

type Meter struct {
	st  Store
	cfg func() settings.Settings
	now func() time.Time

	writeMu     sync.Mutex
	applyTariff TariffApplier

	mu           sync.Mutex
	last         time.Time
	lastInterval time.Duration
	labels       map[string]string
	counterReady bool
}

func NewMeter(st Store, cfg func() settings.Settings) *Meter {
	m := &Meter{st: st, cfg: cfg, now: time.Now, labels: map[string]string{}}
	if r, ok := st.(gpuCardsReader); ok {
		cards, err := r.GPUCards()
		if err != nil {
			log.Printf("energy: gpu card names: %v", err)
		}
		for _, c := range cards {
			if c.Name != "" {
				m.labels["gpu:"+c.Key] = metrics.GPULabel(c.Key, c.Name, c.Source)
			}
		}
	}
	return m
}

type gpuCardsReader interface {
	GPUCards() ([]store.GPUCard, error)
}

func (m *Meter) Add(now time.Time, pb *metrics.PowerBreakdown) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	s := m.cfg()
	interval := time.Duration(s.SampleIntervalSec) * time.Second

	m.mu.Lock()
	prev, prevInterval := m.last, m.lastInterval
	m.last, m.lastInterval = now, interval
	if pb != nil {
		for _, c := range pb.Components {
			if c.Label != "" {
				m.labels[c.Key] = c.Label
			}
		}
	}
	m.mu.Unlock()

	counter := s.Energy.CounterEnabled
	if counter {
		if err := m.ensureCounterStart(now); err != nil {
			return err
		}
	}
	if pb == nil || prev.IsZero() || !now.After(prev) {
		return nil
	}
	dt := now.Sub(prev)
	if dt > gapIntervals*max(interval, prevInterval) {
		return nil
	}
	loc := s.Location()
	currency := ""
	if HasTariff(s.Energy) {
		currency = s.Energy.Currency
	}
	var hours []store.EnergyHour
	for a := prev; a.Before(now); {
		h := hourStart(a, loc)
		b := h.Add(time.Hour)
		if b.After(now) {
			b = now
		}
		part := b.Sub(a)
		price := PricePerKWh(s.Energy, a.Add(part/2), loc)
		rows := make([]store.EnergyRow, 0, len(pb.Components))
		for _, c := range pb.Components {
			wh := c.Watts * part.Hours()
			rows = append(rows, store.EnergyRow{Component: c.Key, Currency: currency, Wh: wh, Cost: wh / 1000 * price})
		}
		hours = append(hours, store.EnergyHour{Hour: h, Rows: rows})
		a = b
	}
	return m.st.AddEnergyHours(hours, counter)
}

func (m *Meter) ensureCounterStart(now time.Time) error {
	m.mu.Lock()
	ready := m.counterReady
	m.mu.Unlock()
	if ready {
		return nil
	}
	c, err := m.st.Counter()
	if err != nil {
		return err
	}
	if c.ResetAt.IsZero() {
		if err := m.st.ResetCounter(now); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.counterReady = true
	m.mu.Unlock()
	return nil
}

func (m *Meter) Exclusive(fn func() error) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	return fn()
}

func (m *Meter) CloseMonths(now time.Time) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	first, ok, err := m.st.EarliestEnergyHour()
	if err != nil || !ok {
		return err
	}
	loc := m.cfg().Location()
	cur := monthStart(now, loc)
	for ms := monthStart(first, loc); ms.Before(cur); ms = ms.AddDate(0, 1, 0) {
		next := ms.AddDate(0, 1, 0)
		if now.Sub(next) < closeGrace {
			continue
		}
		key := ms.Format("2006-01")
		closed, err := m.st.MonthClosed(key)
		if err != nil {
			return err
		}
		if closed {
			continue
		}
		rows, err := m.st.EnergyBetween(ms, next)
		if err != nil {
			return err
		}
		start, ok, err := m.st.FirstEnergyHour(ms, next)
		if err != nil {
			return err
		}
		partial := ok && start.Sub(ms) > partialAfter
		if err := m.st.CloseMonth(key, rows, now, partial); err != nil {
			return err
		}
	}
	return nil
}

func (m *Meter) Backfill(samples HistoryReader) error {
	if _, ok, err := m.st.EarliestEnergyHour(); err != nil || ok {
		return err
	}
	s := m.cfg()
	loc := s.Location()
	limit := gapIntervals * time.Duration(s.SampleIntervalSec) * time.Second
	currency := ""
	if HasTariff(s.Energy) {
		currency = s.Energy.Currency
	}
	type acc struct{ wh, cost float64 }
	hours := map[int64]*acc{}
	var prev time.Time
	// SQLite has a single connection: nothing can be written while ScanCPUWatts is iterating.
	err := samples.ScanCPUWatts(func(at time.Time, w float64) {
		defer func() { prev = at }()
		if prev.IsZero() || !at.After(prev) || at.Sub(prev) > limit {
			return
		}
		wh := w * at.Sub(prev).Hours()
		h := hourStart(at, loc).Unix()
		a := hours[h]
		if a == nil {
			a = &acc{}
			hours[h] = a
		}
		a.wh += wh
		a.cost += wh / 1000 * PricePerKWh(s.Energy, at, loc)
	})
	if err != nil {
		return err
	}
	out := make([]store.EnergyHour, 0, len(hours))
	for h, a := range hours {
		out = append(out, store.EnergyHour{Hour: time.Unix(h, 0), Rows: []store.EnergyRow{
			{Component: "cpu", Currency: currency, Wh: a.wh, Cost: a.cost},
		}})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hour.Before(out[j].Hour) })
	_, err = m.st.BackfillEnergy(out)
	return err
}

func (m *Meter) Summary(now time.Time) (Summary, error) {
	loc := m.cfg().Location()
	day := dayStart(now, loc)
	month := monthStart(now, loc)
	var s Summary
	var err error
	if s.Today, err = m.between(day, day.AddDate(0, 0, 1)); err != nil {
		return s, err
	}
	if s.Yesterday, err = m.between(day.AddDate(0, 0, -1), day); err != nil {
		return s, err
	}
	if s.ThisMonth, err = m.between(month, month.AddDate(0, 1, 0)); err != nil {
		return s, err
	}
	s.LastMonth, err = m.between(month.AddDate(0, -1, 0), month)
	return s, err
}

func (m *Meter) Period(from, to time.Time) (Totals, error) {
	if !from.Before(to) {
		return m.totals(nil), nil
	}
	loc := m.cfg().Location()
	now := m.now()
	hf, ht := hourStart(from, loc), hourStart(to, loc)
	var parts []part
	edge := func(h time.Time) error {
		end := h.Add(time.Hour)
		if now.Before(end) {
			end = now
		}
		lo, hi := from, to
		if lo.Before(h) {
			lo = h
		}
		if hi.After(end) {
			hi = end
		}
		if !end.After(h) || !hi.After(lo) {
			return nil
		}
		rows, err := m.st.EnergyBetween(h, h.Add(time.Hour))
		parts = append(parts, part{rows, float64(hi.Sub(lo)) / float64(end.Sub(h))})
		return err
	}
	if hf.Equal(ht) {
		if err := edge(hf); err != nil {
			return Totals{}, err
		}
		return m.totals(parts), nil
	}
	fullFrom := hf
	if !from.Equal(hf) {
		fullFrom = hf.Add(time.Hour)
		if err := edge(hf); err != nil {
			return Totals{}, err
		}
	}
	if fullFrom.Before(ht) {
		rows, err := m.st.EnergyBetween(fullFrom, ht)
		if err != nil {
			return Totals{}, err
		}
		parts = append(parts, part{rows, 1})
	}
	if to.After(ht) {
		if err := edge(ht); err != nil {
			return Totals{}, err
		}
	}
	return m.totals(parts), nil
}

type part struct {
	rows []store.EnergyRow
	k    float64
}

func (m *Meter) Months(now time.Time) ([]MonthView, error) {
	journal, err := m.st.Months()
	if err != nil {
		return nil, err
	}
	loc := m.cfg().Location()
	ms := monthStart(now, loc)
	key := ms.Format("2006-01")
	var out []MonthView
	if !slices.ContainsFunc(journal, func(j store.MonthRow) bool { return j.Month == key }) {
		cur, err := m.between(ms, ms.AddDate(0, 1, 0))
		if err != nil {
			return nil, err
		}
		out = append(out, MonthView{Month: key, Totals: cur})
	}
	for _, j := range journal {
		at := j.ClosedAt
		out = append(out, MonthView{Month: j.Month, Closed: true, ClosedAt: &at, Partial: j.Partial,
			Totals: m.totals([]part{{j.Rows, 1}})})
	}
	return out, nil
}

func (m *Meter) CounterView() (*metrics.CounterView, error) {
	if !m.cfg().Energy.CounterEnabled {
		return nil, nil
	}
	c, err := m.st.Counter()
	if err != nil {
		return nil, err
	}
	t := m.totals([]part{{c.Rows, 1}})
	return &metrics.CounterView{Since: c.ResetAt, Wh: t.Wh, Cost: t.Cost, Components: t.Components}, nil
}

func (m *Meter) ResetCounter(now time.Time) error {
	if err := m.st.ResetCounter(now); err != nil {
		return err
	}
	m.mu.Lock()
	m.counterReady = true
	m.mu.Unlock()
	return nil
}

func (m *Meter) between(from, to time.Time) (Totals, error) {
	rows, err := m.st.EnergyBetween(from, to)
	if err != nil {
		return Totals{}, err
	}
	return m.totals([]part{{rows, 1}}), nil
}

func (m *Meter) totals(parts []part) Totals {
	t := Totals{Cost: map[string]float64{}, Components: []ComponentTotal{}}
	idx := map[string]int{}
	cards := m.cfg().GPUCards
	for _, p := range parts {
		for _, r := range p.rows {
			wh, cost := r.Wh*p.k, r.Cost*p.k
			i, ok := idx[r.Component]
			if !ok {
				i = len(t.Components)
				idx[r.Component] = i
				t.Components = append(t.Components, ComponentTotal{
					Key: r.Component, Label: m.label(r.Component, cards), Cost: map[string]float64{},
				})
			}
			t.Wh += wh
			t.Components[i].Wh += wh
			if r.Currency != "" {
				t.Cost[r.Currency] += cost
				t.Components[i].Cost[r.Currency] += cost
			}
		}
	}
	sort.SliceStable(t.Components, func(i, j int) bool {
		a, b := componentOrder(t.Components[i].Key), componentOrder(t.Components[j].Key)
		if a != b {
			return a < b
		}
		return t.Components[i].Key < t.Components[j].Key
	})
	return t
}

func componentOrder(key string) int {
	switch {
	case key == "cpu":
		return 0
	case strings.HasPrefix(key, "gpu:"):
		return 1
	case key == "disks":
		return 2
	case key == "other":
		return 3
	}
	return 4
}

func (m *Meter) label(key string, cards map[string]settings.GPUCard) string {
	if a := cards[strings.TrimPrefix(key, "gpu:")].Alias; a != "" {
		return a
	}
	m.mu.Lock()
	l, ok := m.labels[key]
	m.mu.Unlock()
	if ok {
		return l
	}
	switch {
	case key == "cpu":
		return "CPU"
	case key == "disks":
		return "Disks"
	case key == "other":
		return "Other"
	case key == "gpu:"+store.RemovedGPUs:
		return "Removed GPUs"
	case strings.HasPrefix(key, "gpu:"):
		return "GPU " + strings.TrimPrefix(key, "gpu:")
	}
	return key
}

func (m *Meter) SetTariffApplier(apply TariffApplier) {
	m.writeMu.Lock()
	m.applyTariff = apply
	m.writeMu.Unlock()
}

func (m *Meter) Tariffs() ([]store.Tariff, error) { return m.st.Tariffs() }

func (m *Meter) SeedTariff(now time.Time) error {
	at := now
	first, ok, err := m.st.EarliestEnergyHour()
	if err != nil {
		return err
	}
	if ok {
		at = first
	}
	_, err = m.st.SeedTariff(m.cfg().Energy.Tariff(), at)
	return err
}

func (m *Meter) DeleteTariff(id int64, now time.Time) (hours int, err error) {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	apply := m.applyTariff
	if apply == nil {
		apply = func(fn func(settings.Settings, settings.TariffSetter) error) error {
			return fn(m.cfg(), func(_ settings.Tariff, save func([]byte) error) error { return save(nil) })
		}
	}
	err = apply(func(cur settings.Settings, set settings.TariffSetter) error {
		var e error
		hours, e = m.deleteTariff(id, now, cur.Location(), set)
		return e
	})
	return hours, err
}

// Runs under the settings mutex: calling m.cfg here deadlocks.
func (m *Meter) deleteTariff(id int64, now time.Time, loc *time.Location, set settings.TariffSetter) (hours int, err error) {
	list, err := m.st.Tariffs()
	if err != nil {
		return 0, err
	}
	idx := slices.IndexFunc(list, func(t store.Tariff) bool { return t.ID == id })
	switch {
	case idx < 0:
		return 0, store.ErrTariffNotFound
	case len(list) == 1:
		return 0, store.ErrLastTariff
	}
	reprice := historyPricer(slices.Delete(slices.Clone(list), idx, idx+1), loc)
	openFrom, err := m.openFrom(loc)
	if err != nil {
		return 0, err
	}
	if idx == 0 {
		err = set(list[1].Tariff, func(data []byte) error {
			var e error
			hours, e = m.st.DeleteTariffAndReprice(id, reprice, openFrom, now, data)
			return e
		})
		return hours, err
	}
	return m.st.DeleteTariffAndReprice(id, reprice, openFrom, now, nil)
}

func historyPricer(list []store.Tariff, loc *time.Location) store.RepriceFunc {
	return func(at time.Time) (float64, string) {
		i := slices.IndexFunc(list, func(t store.Tariff) bool { return !t.EnteredAt.After(at) })
		if i < 0 {
			i = len(list) - 1
		}
		e := settings.Energy{}.WithTariff(list[i].Tariff)
		if !HasTariff(e) {
			return 0, ""
		}
		return PricePerKWh(e, at, loc), e.Currency
	}
}

func (m *Meter) openFrom(loc *time.Location) (time.Time, error) {
	last, ok, err := m.st.LatestClosedMonth()
	if err != nil || !ok {
		return time.Time{}, err
	}
	ms, err := time.ParseInLocation("2006-01", last, loc)
	if err != nil {
		return time.Time{}, err
	}
	return ms.AddDate(0, 1, 0), nil
}
