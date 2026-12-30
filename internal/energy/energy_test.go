package energy_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	return loc
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func testSettings(tz string, priceDay float64) *settings.Settings {
	s := settings.Defaults(config.Config{})
	s.Timezone = tz
	s.SampleIntervalSec = 2
	s.Energy.Currency = "RUB"
	s.Energy.PriceDay = priceDay
	s.Energy.CounterEnabled = true
	return &s
}

func newMeter(st energy.Store, s *settings.Settings) *energy.Meter {
	return energy.NewMeter(st, func() settings.Settings { return *s })
}

func rowsByKey(rows []store.EnergyRow) map[string]store.EnergyRow {
	out := map[string]store.EnergyRow{}
	for _, r := range rows {
		out[r.Component+"/"+r.Currency] = r
	}
	return out
}

func between(t *testing.T, st *store.Store, from, to time.Time) map[string]store.EnergyRow {
	t.Helper()
	rows, err := st.EnergyBetween(from, to)
	require.NoError(t, err)
	return rowsByKey(rows)
}

func TestPricePerKWh(t *testing.T) {
	msk := mustLoc(t, "Europe/Moscow")
	at := func(h, m int) time.Time { return time.Date(2026, 10, 29, h, m, 0, 0, msk) }
	single := settings.Energy{PriceDay: 6.5, NightStart: "23:00", NightEnd: "07:00"}
	two := settings.Energy{PriceDay: 6.5, PriceNight: 3, TwoZone: true, NightStart: "23:00", NightEnd: "07:00"}
	inner := settings.Energy{PriceDay: 6.5, PriceNight: 3, TwoZone: true, NightStart: "01:00", NightEnd: "05:00"}
	empty := settings.Energy{PriceDay: 6.5, PriceNight: 3, TwoZone: true, NightStart: "03:00", NightEnd: "03:00"}

	cases := []struct {
		name string
		e    settings.Energy
		t    time.Time
		want float64
	}{
		{"single zone, day", single, at(12, 0), 6.5},
		{"single zone, night", single, at(2, 0), 6.5},
		{"no tariff", settings.Energy{}, at(12, 0), 0},
		{"two zones without prices", settings.Energy{TwoZone: true, NightStart: "23:00", NightEnd: "07:00"}, at(2, 0), 0},
		{"two zones 22:59 day", two, at(22, 59), 6.5},
		{"two zones 23:00 night", two, at(23, 0), 3},
		{"two zones 03:00 night", two, at(3, 0), 3},
		{"two zones 06:59 night", two, at(6, 59), 3},
		{"two zones 07:00 day", two, at(7, 0), 6.5},
		{"zone: 20:00 UTC is 23:00 MSK, night", two, time.Date(2026, 10, 29, 20, 0, 0, 0, time.UTC), 3},
		{"zone: 03:30 UTC is 06:30 MSK, night", two, time.Date(2026, 10, 29, 3, 30, 0, 0, time.UTC), 3},
		{"zone: 04:00 UTC is 07:00 MSK, day", two, time.Date(2026, 10, 29, 4, 0, 0, 0, time.UTC), 6.5},
		{"night within a day 00:30 day", inner, at(0, 30), 6.5},
		{"night within a day 01:00 night", inner, at(1, 0), 3},
		{"night within a day 05:00 day", inner, at(5, 0), 6.5},
		{"empty night", empty, at(3, 0), 6.5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.InDelta(t, c.want, energy.PricePerKWh(c.e, c.t, msk), 1e-12)
		})
	}
	require.False(t, energy.HasTariff(settings.Energy{}))
	require.True(t, energy.HasTariff(single))
	require.True(t, energy.HasTariff(settings.Energy{TwoZone: true, PriceNight: 2}))
}

func breakdown() *metrics.PowerBreakdown {
	return &metrics.PowerBreakdown{
		Components: []metrics.PowerComponent{
			{Key: "cpu", Label: "CPU", Watts: 36},
			{Key: "gpu:vm#0", Label: "RTX · vm", Watts: 72},
			{Key: "disks", Label: "Disks", Watts: 18, Estimated: true},
		},
		TotalWatts: 126,
	}
}

func TestMeterAdd_IntegratesPerComponentIntoLocalHour(t *testing.T) {
	st := openStore(t)
	s := testSettings("Asia/Kolkata", 5)
	m := newMeter(st, s)

	t0 := time.Date(2026, 10, 29, 10, 19, 58, 0, time.UTC)
	require.NoError(t, m.Add(t0, breakdown()))
	_, ok, err := st.EarliestEnergyHour()
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, m.Add(t0.Add(2*time.Second), breakdown()))
	hour := time.Date(2026, 10, 29, 9, 30, 0, 0, time.UTC)
	first, ok, err := st.EarliestEnergyHour()
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, first.Equal(hour))

	got := between(t, st, hour, hour.Add(time.Hour))
	require.Len(t, got, 3)
	require.InDelta(t, 0.02, got["cpu/RUB"].Wh, 1e-12)
	require.InDelta(t, 0.04, got["gpu:vm#0/RUB"].Wh, 1e-12)
	require.InDelta(t, 0.01, got["disks/RUB"].Wh, 1e-12)
	require.InDelta(t, 0.02/1000*5, got["cpu/RUB"].Cost, 1e-15)
}

func TestMeterAdd_GapOverThreeIntervalsNotIntegrated(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	t0 := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, m.Add(t0, breakdown()))
	require.NoError(t, m.Add(t0.Add(7*time.Second), breakdown()))
	_, ok, err := st.EarliestEnergyHour()
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, m.Add(t0.Add(9*time.Second), breakdown()))
	got := between(t, st, t0, t0.Add(time.Hour))
	require.InDelta(t, 0.02, got["cpu/"].Wh, 1e-12)
}

func TestMeterAdd_CostByTariffAtThatMoment(t *testing.T) {
	st := openStore(t)
	s := testSettings("Europe/Moscow", 6)
	s.Energy.TwoZone = true
	s.Energy.PriceNight = 3
	m := newMeter(st, s)
	msk := mustLoc(t, "Europe/Moscow")
	pb := &metrics.PowerBreakdown{Components: []metrics.PowerComponent{{Key: "cpu", Watts: 1800}}, TotalWatts: 1800}

	night := time.Date(2026, 10, 29, 23, 30, 0, 0, msk)
	require.NoError(t, m.Add(night, pb))
	require.NoError(t, m.Add(night.Add(2*time.Second), pb))
	day := time.Date(2026, 10, 30, 12, 0, 0, 0, msk)
	require.NoError(t, m.Add(day, pb))
	require.NoError(t, m.Add(day.Add(2*time.Second), pb))

	nh := time.Date(2026, 10, 29, 23, 0, 0, 0, msk)
	require.InDelta(t, 0.003, between(t, st, nh, nh.Add(time.Hour))["cpu/RUB"].Cost, 1e-12)
	dh := time.Date(2026, 10, 30, 12, 0, 0, 0, msk)
	require.InDelta(t, 0.006, between(t, st, dh, dh.Add(time.Hour))["cpu/RUB"].Cost, 1e-12)
}

func TestSummary_CalendarBoundariesInSettingsZone(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	m := newMeter(st, testSettings("Europe/Moscow", 0))
	add := func(y int, mo time.Month, d, h int, wh float64) {
		require.NoError(t, st.AddEnergy(time.Date(y, mo, d, h, 0, 0, 0, msk),
			[]store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: wh, Cost: wh / 100}}, false))
	}
	add(2026, 10, 29, 0, 100)
	add(2026, 10, 29, 1, 1000)
	add(2026, 10, 28, 23, 10)
	add(2026, 10, 1, 0, 5)
	add(2026, 9, 30, 23, 7)
	add(2026, 9, 1, 0, 3)
	add(2026, 8, 31, 23, 1e6)

	sum, err := m.Summary(time.Date(2026, 10, 29, 10, 0, 0, 0, msk))
	require.NoError(t, err)
	require.InDelta(t, 1100, sum.Today.Wh, 1e-9)
	require.InDelta(t, 10, sum.Yesterday.Wh, 1e-9)
	require.InDelta(t, 1115, sum.ThisMonth.Wh, 1e-9)
	require.InDelta(t, 10, sum.LastMonth.Wh, 1e-9)
	require.InDelta(t, 11, sum.Today.Cost["RUB"], 1e-9)
	require.Len(t, sum.Today.Components, 1)
	require.Equal(t, "cpu", sum.Today.Components[0].Key)
	require.Equal(t, "CPU", sum.Today.Components[0].Label)
}

func TestSummary_CurrenciesNotSummedAndNoTariffHasNoCost(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	h := time.Date(2026, 10, 29, 8, 0, 0, 0, time.UTC)
	require.NoError(t, st.AddEnergy(h, []store.EnergyRow{
		{Component: "cpu", Currency: "RUB", Wh: 1000, Cost: 6.5},
		{Component: "cpu", Currency: "USD", Wh: 500, Cost: 0.1},
		{Component: "disks", Currency: "", Wh: 250},
	}, false))
	sum, err := m.Summary(h.Add(2 * time.Hour))
	require.NoError(t, err)
	require.InDelta(t, 1750, sum.Today.Wh, 1e-9)
	require.Equal(t, map[string]float64{"RUB": 6.5, "USD": 0.1}, sum.Today.Cost)
	comps := map[string]energy.ComponentTotal{}
	for _, c := range sum.Today.Components {
		comps[c.Key] = c
	}
	require.InDelta(t, 1500, comps["cpu"].Wh, 1e-9)
	require.Empty(t, comps["disks"].Cost)
	require.InDelta(t, 250, comps["disks"].Wh, 1e-9)

	st2 := openStore(t)
	require.NoError(t, st2.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "", Wh: 10}}, false))
	sum, err = newMeter(st2, testSettings("UTC", 0)).Summary(h)
	require.NoError(t, err)
	require.InDelta(t, 10, sum.Today.Wh, 1e-9)
	require.NotNil(t, sum.Today.Cost)
	require.Empty(t, sum.Today.Cost)
}

func TestPeriod_PartialEdgeHoursProportional(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	at := func(h, mi int) time.Time { return time.Date(2026, 10, 29, h, mi, 0, 0, time.UTC) }
	for h, wh := range map[int]float64{13: 1000, 14: 100, 15: 200, 16: 1000} {
		require.NoError(t, st.AddEnergy(at(h, 0), []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: wh, Cost: wh / 10}}, false))
	}
	p, err := m.Period(at(14, 30), at(15, 15))
	require.NoError(t, err)
	require.InDelta(t, 50+50, p.Wh, 1e-9)
	require.InDelta(t, 10, p.Cost["RUB"], 1e-9)
	require.InDelta(t, 100, p.Components[0].Wh, 1e-9)

	p, err = m.Period(at(14, 15), at(14, 45))
	require.NoError(t, err)
	require.InDelta(t, 50, p.Wh, 1e-9)

	p, err = m.Period(at(14, 0), at(16, 0))
	require.NoError(t, err)
	require.InDelta(t, 300, p.Wh, 1e-9)
}

func TestCloseMonths_OnceIncludingStartAfterFirst(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	m := newMeter(st, testSettings("Europe/Moscow", 6.5))
	add := func(mo time.Month, d int, wh float64) {
		require.NoError(t, st.AddEnergy(time.Date(2026, mo, d, 12, 0, 0, 0, msk),
			[]store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: wh, Cost: wh / 1000 * 6.5}}, false))
	}
	add(8, 15, 2000)
	add(9, 10, 3000)
	add(10, 2, 400)

	now := time.Date(2026, 10, 3, 12, 0, 0, 0, msk)
	require.NoError(t, m.CloseMonths(now))
	add(9, 10, 999)
	require.NoError(t, m.CloseMonths(now.Add(time.Minute)))

	months, err := st.Months()
	require.NoError(t, err)
	require.Len(t, months, 2)
	require.Equal(t, "2026-09", months[0].Month)
	require.InDelta(t, 3000, rowsByKey(months[0].Rows)["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 19.5, rowsByKey(months[0].Rows)["cpu/RUB"].Cost, 1e-9)
	require.Equal(t, "2026-08", months[1].Month)

	views, err := m.Months(now)
	require.NoError(t, err)
	require.Len(t, views, 3)
	require.Equal(t, "2026-10", views[0].Month)
	require.False(t, views[0].Closed)
	require.InDelta(t, 400, views[0].Wh, 1e-9)
	require.True(t, views[1].Closed)
	require.NotNil(t, views[1].ClosedAt)
	require.InDelta(t, 3000, views[1].Wh, 1e-9)
	require.InDelta(t, 19.5, views[1].Cost["RUB"], 1e-9)
}

func TestCloseMonths_MonthBoundaryInSettingsZone(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	m := newMeter(st, testSettings("Europe/Moscow", 0))
	require.NoError(t, st.AddEnergy(time.Date(2026, 10, 1, 1, 0, 0, 0, msk), []store.EnergyRow{{Component: "cpu", Wh: 5}}, false))
	require.NoError(t, st.AddEnergy(time.Date(2026, 9, 30, 23, 0, 0, 0, msk), []store.EnergyRow{{Component: "cpu", Wh: 7}}, false))
	require.NoError(t, m.CloseMonths(time.Date(2026, 11, 2, 0, 0, 0, 0, msk)))
	months, err := st.Months()
	require.NoError(t, err)
	require.Len(t, months, 2)
	require.InDelta(t, 5, months[0].Rows[0].Wh, 1e-9)
	require.InDelta(t, 7, months[1].Rows[0].Wh, 1e-9)
}

func TestBackfill_OnceFromSamplesCPUWatts(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 5))
	t0 := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	snap := func(dt time.Duration, w float64) metrics.Snapshot {
		return metrics.Snapshot{Time: t0.Add(dt), Power: &metrics.Power{CPUWatts: w}}
	}
	for _, s := range []metrics.Snapshot{
		snap(0, 999),
		snap(2*time.Second, 36),
		snap(4*time.Second, 72),
		snap(60*time.Second, 1000),
		snap(62*time.Second, 18),
	} {
		require.NoError(t, st.Insert(s))
	}
	require.NoError(t, m.Backfill(st))
	want := (36.0 + 72 + 18) * 2 / 3600
	got := between(t, st, t0, t0.Add(time.Hour))["cpu/RUB"]
	require.InDelta(t, want, got.Wh, 1e-12)
	require.InDelta(t, want/1000*5, got.Cost, 1e-15)

	require.NoError(t, m.Backfill(st))
	require.InDelta(t, want, between(t, st, t0, t0.Add(time.Hour))["cpu/RUB"].Wh, 1e-12)
}

func TestBackfill_SkippedWhenHourlyNotEmpty(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	t0 := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	require.NoError(t, st.AddEnergy(t0.Add(5*time.Hour), []store.EnergyRow{{Component: "cpu", Wh: 1}}, false))
	require.NoError(t, st.Insert(metrics.Snapshot{Time: t0, Power: &metrics.Power{CPUWatts: 10}}))
	require.NoError(t, st.Insert(metrics.Snapshot{Time: t0.Add(2 * time.Second), Power: &metrics.Power{CPUWatts: 10}}))
	require.NoError(t, m.Backfill(st))
	require.Empty(t, between(t, st, t0, t0.Add(time.Hour)))
}

func TestCounter_OnlyWhenEnabledSurvivesRestartAndResets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	st, err := store.Open(path)
	require.NoError(t, err)
	s := testSettings("UTC", 5)
	m := newMeter(st, s)
	pb := &metrics.PowerBreakdown{Components: []metrics.PowerComponent{{Key: "cpu", Label: "CPU", Watts: 1800}}, TotalWatts: 1800}
	t0 := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

	require.NoError(t, m.Add(t0, pb))
	require.NoError(t, m.Add(t0.Add(2*time.Second), pb))
	v, err := m.CounterView()
	require.NoError(t, err)
	require.NotNil(t, v)
	require.InDelta(t, 1, v.Wh, 1e-9)
	require.InDelta(t, 0.005, v.Cost["RUB"], 1e-12)
	require.True(t, v.Since.Equal(t0))
	require.Len(t, v.Components, 1)

	s.Energy.CounterEnabled = false
	require.NoError(t, m.Add(t0.Add(4*time.Second), pb))
	v, err = m.CounterView()
	require.NoError(t, err)
	require.Nil(t, v)

	s.Energy.CounterEnabled = true
	require.NoError(t, st.Close())
	st, err = store.Open(path)
	require.NoError(t, err)
	defer st.Close()
	m = newMeter(st, s)
	v, err = m.CounterView()
	require.NoError(t, err)
	require.InDelta(t, 1, v.Wh, 1e-9)
	require.True(t, v.Since.Equal(t0))

	resetAt := t0.Add(time.Hour)
	require.NoError(t, m.ResetCounter(resetAt))
	v, err = m.CounterView()
	require.NoError(t, err)
	require.Zero(t, v.Wh)
	require.Empty(t, v.Cost)
	require.True(t, v.Since.Equal(resetAt))
}

func TestCloseMonths_WaitsGraceAfterMidnight(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	m := newMeter(st, testSettings("Europe/Moscow", 0))
	require.NoError(t, st.AddEnergy(time.Date(2026, 9, 30, 23, 0, 0, 0, msk), []store.EnergyRow{{Component: "cpu", Wh: 7}}, false))

	require.NoError(t, m.CloseMonths(time.Date(2026, 10, 1, 0, 1, 0, 0, msk)))
	closed, err := st.MonthClosed("2026-09")
	require.NoError(t, err)
	require.False(t, closed)

	require.NoError(t, m.CloseMonths(time.Date(2026, 10, 1, 0, 6, 0, 0, msk)))
	closed, err = st.MonthClosed("2026-09")
	require.NoError(t, err)
	require.True(t, closed)
}

func TestPeriod_CurrentHourCountsElapsedPartOnly(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	now := time.Date(2026, 10, 29, 14, 20, 0, 0, time.UTC)
	energy.SetClock(m, func() time.Time { return now })
	cur := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)
	require.NoError(t, st.AddEnergy(cur.Add(-time.Hour), []store.EnergyRow{{Component: "cpu", Wh: 60}}, false))
	require.NoError(t, st.AddEnergy(cur, []store.EnergyRow{{Component: "cpu", Wh: 100}}, false))

	p, err := m.Period(now.Add(-time.Hour), now)
	require.NoError(t, err)
	require.InDelta(t, 40+100, p.Wh, 1e-9)

	p, err = m.Period(cur, cur.Add(10*time.Minute))
	require.NoError(t, err)
	require.InDelta(t, 50, p.Wh, 1e-9)
}

func TestMeterAdd_TickAcrossHourSplitsProportionally(t *testing.T) {
	st := openStore(t)
	s := testSettings("Europe/Moscow", 6)
	s.Energy.TwoZone = true
	s.Energy.PriceNight = 3
	s.Energy.NightStart, s.Energy.NightEnd = "23:00", "07:00"
	m := newMeter(st, s)
	msk := mustLoc(t, "Europe/Moscow")
	pb := &metrics.PowerBreakdown{Components: []metrics.PowerComponent{{Key: "cpu", Watts: 3600}}, TotalWatts: 3600}

	t0 := time.Date(2026, 10, 29, 22, 59, 59, 500_000_000, msk)
	require.NoError(t, m.Add(t0, pb))
	require.NoError(t, m.Add(t0.Add(2*time.Second), pb))

	h22 := time.Date(2026, 10, 29, 22, 0, 0, 0, msk)
	h23 := h22.Add(time.Hour)
	day := between(t, st, h22, h23)["cpu/RUB"]
	night := between(t, st, h23, h23.Add(time.Hour))["cpu/RUB"]
	require.InDelta(t, 0.5, day.Wh, 1e-9)
	require.InDelta(t, 1.5, night.Wh, 1e-9)
	require.InDelta(t, 0.5/1000*6, day.Cost, 1e-12)
	require.InDelta(t, 1.5/1000*3, night.Cost, 1e-12)

	v, err := m.CounterView()
	require.NoError(t, err)
	require.InDelta(t, 2, v.Wh, 1e-9)
}

func TestCloseMonths_MarksPartialWhenDataStartsLate(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	m := newMeter(st, testSettings("Europe/Moscow", 0))
	add := func(mo time.Month, d, h int) {
		require.NoError(t, st.AddEnergy(time.Date(2026, mo, d, h, 0, 0, 0, msk), []store.EnergyRow{{Component: "cpu", Wh: 1}}, false))
	}
	add(8, 20, 12)
	add(9, 1, 23)
	add(9, 15, 12)
	add(10, 5, 0)
	require.NoError(t, m.CloseMonths(time.Date(2026, 10, 5, 12, 0, 0, 0, msk)))

	months, err := st.Months()
	require.NoError(t, err)
	require.Len(t, months, 2)
	require.Equal(t, "2026-09", months[0].Month)
	require.False(t, months[0].Partial)
	require.Equal(t, "2026-08", months[1].Month)
	require.True(t, months[1].Partial)

	views, err := m.Months(time.Date(2026, 10, 5, 12, 0, 0, 0, msk))
	require.NoError(t, err)
	require.Len(t, views, 3)
	require.False(t, views[0].Partial)
	require.False(t, views[1].Partial)
	require.True(t, views[2].Partial)
}

func TestMonths_CurrentMonthAlreadyClosedShownOnce(t *testing.T) {
	st := openStore(t)
	msk := mustLoc(t, "Europe/Moscow")
	s := testSettings("Europe/Moscow", 0)
	m := newMeter(st, s)
	require.NoError(t, st.AddEnergy(time.Date(2026, 10, 15, 12, 0, 0, 0, msk), []store.EnergyRow{{Component: "cpu", Wh: 10}}, false))
	closeAt := time.Date(2026, 11, 1, 0, 10, 0, 0, msk)
	require.NoError(t, m.CloseMonths(closeAt))

	s.Timezone = "UTC"
	views, err := m.Months(closeAt)
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, "2026-10", views[0].Month)
	require.True(t, views[0].Closed)
	require.InDelta(t, 10, views[0].Wh, 1e-9)
}

func TestDST_Berlin(t *testing.T) {
	ber := mustLoc(t, "Europe/Berlin")
	utc := func(mo time.Month, d, h, mi int) time.Time { return time.Date(2026, mo, d, h, mi, 0, 0, time.UTC) }

	t.Run("DST days have 23 and 25 hours", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			from, to   time.Time
			hours      int
			now        time.Time
			yesterdayH int
		}{
			{"spring", utc(3, 28, 23, 0), utc(3, 29, 22, 0), 23, utc(3, 29, 20, 0), 24},
			{"autumn", utc(10, 24, 22, 0), utc(10, 25, 23, 0), 25, utc(10, 25, 20, 0), 24},
		} {
			t.Run(c.name, func(t *testing.T) {
				st := openStore(t)
				m := newMeter(st, testSettings("Europe/Berlin", 0))
				for h := c.from.Add(-24 * time.Hour); h.Before(c.to.Add(2 * time.Hour)); h = h.Add(time.Hour) {
					require.NoError(t, st.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Wh: 1}}, false))
				}
				sum, err := m.Summary(c.now)
				require.NoError(t, err)
				require.InDelta(t, float64(c.hours), sum.Today.Wh, 1e-9)
				require.InDelta(t, float64(c.yesterdayH), sum.Yesterday.Wh, 1e-9)

				p, err := m.Period(c.from, c.to)
				require.NoError(t, err)
				require.InDelta(t, float64(c.hours), p.Wh, 1e-9)
			})
		}
	})

	t.Run("repeated autumn hour is two hours", func(t *testing.T) {
		st := openStore(t)
		m := newMeter(st, testSettings("Europe/Berlin", 0))
		pb := &metrics.PowerBreakdown{Components: []metrics.PowerComponent{{Key: "cpu", Watts: 1800}}, TotalWatts: 1800}
		for _, t0 := range []time.Time{utc(10, 25, 0, 30), utc(10, 25, 1, 30)} {
			require.NoError(t, m.Add(t0, pb))
			require.NoError(t, m.Add(t0.Add(2*time.Second), pb))
		}
		require.InDelta(t, 1, between(t, st, utc(10, 25, 0, 0), utc(10, 25, 1, 0))["cpu/"].Wh, 1e-9)
		require.InDelta(t, 1, between(t, st, utc(10, 25, 1, 0), utc(10, 25, 2, 0))["cpu/"].Wh, 1e-9)

		p, err := m.Period(utc(10, 25, 1, 0), utc(10, 25, 1, 30))
		require.NoError(t, err)
		require.InDelta(t, 0.5, p.Wh, 1e-9)
	})

	t.Run("night tariff follows local time after DST", func(t *testing.T) {
		two := settings.Energy{PriceDay: 6, PriceNight: 3, TwoZone: true, NightStart: "23:00", NightEnd: "07:00"}
		cases := []struct {
			name string
			t    time.Time
			want float64
		}{
			{"spring 04:30 UTC is 06:30 CEST, night", utc(3, 29, 4, 30), 3},
			{"spring 05:00 UTC is 07:00 CEST, day", utc(3, 29, 5, 0), 6},
			{"spring 21:00 UTC is 23:00 CEST, night", utc(3, 29, 21, 0), 3},
			{"autumn 05:30 UTC is 06:30 CET, night", utc(10, 25, 5, 30), 3},
			{"autumn 06:00 UTC is 07:00 CET, day", utc(10, 25, 6, 0), 6},
			{"autumn 21:30 UTC is 22:30 CET, day", utc(10, 25, 21, 30), 6},
			{"autumn 22:00 UTC is 23:00 CET, night", utc(10, 25, 22, 0), 3},
		}
		for _, c := range cases {
			require.InDelta(t, c.want, energy.PricePerKWh(two, c.t, ber), 1e-12, c.name)
		}
	})
}
