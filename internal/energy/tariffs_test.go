package energy_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

func rubT(price float64) settings.Tariff {
	return settings.Tariff{Currency: "RUB", PriceDay: price, NightStart: "23:00", NightEnd: "07:00"}
}

func eurT(price float64) settings.Tariff {
	return settings.Tariff{Currency: "EUR", PriceDay: price, NightStart: "23:00", NightEnd: "07:00"}
}

func addTariff(t *testing.T, st *store.Store, at time.Time, tr settings.Tariff) store.Tariff {
	t.Helper()
	got, err := st.AddTariff(store.Tariff{EnteredAt: at, Tariff: tr})
	require.NoError(t, err)
	return got
}

func cpuRow(cur string, wh, cost float64) []store.EnergyRow {
	return []store.EnergyRow{{Component: "cpu", Currency: cur, Wh: wh, Cost: cost}}
}

func TestSeedTariff_FromEarliestHourOnce(t *testing.T) {
	st := openStore(t)
	s := testSettings("UTC", 5)
	m := newMeter(st, s)
	first := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	require.NoError(t, st.AddEnergy(first.Add(time.Hour), cpuRow("RUB", 1, 0.005), false))
	require.NoError(t, st.AddEnergy(first, cpuRow("RUB", 1, 0.005), false))
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	require.NoError(t, m.SeedTariff(now))
	s.Energy.PriceDay = 9
	require.NoError(t, m.SeedTariff(now.Add(time.Hour)))
	got, err := m.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.True(t, got[0].EnteredAt.Equal(first))
	require.Equal(t, rubT(5), got[0].Tariff)

	st2 := openStore(t)
	require.NoError(t, newMeter(st2, testSettings("UTC", 5)).SeedTariff(now))
	got, err = st2.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.True(t, got[0].EnteredAt.Equal(now))
}

func TestDeleteTariff_ClosedMonthInWindowUnchanged(t *testing.T) {
	st := openStore(t)
	s := testSettings("Europe/Moscow", 5)
	m := newMeter(st, s)
	addTariff(t, st, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), rubT(5))
	b := addTariff(t, st, time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC), eurT(0.3))
	addTariff(t, st, time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC), rubT(6))

	sepLast := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	octFirst := time.Date(2026, 9, 30, 21, 0, 0, 0, time.UTC)
	require.NoError(t, st.AddEnergy(sepLast, cpuRow("EUR", 100, 0.03), false))
	require.NoError(t, st.AddEnergy(octFirst, cpuRow("EUR", 100, 0.03), false))
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	require.NoError(t, m.CloseMonths(now))
	journal, err := st.Months()
	require.NoError(t, err)

	n, err := m.DeleteTariff(b.ID, now)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	sep := between(t, st, sepLast, sepLast.Add(time.Hour))
	require.InDelta(t, 0.03, sep["cpu/EUR"].Cost, 1e-12)
	oct := between(t, st, octFirst, octFirst.Add(time.Hour))
	require.Len(t, oct, 1)
	require.InDelta(t, 0.5, oct["cpu/RUB"].Cost, 1e-12)
	after, err := st.Months()
	require.NoError(t, err)
	require.Equal(t, journal, after)
}

func TestDeleteTariff_OldestRepricedByNext(t *testing.T) {
	st := openStore(t)
	s := testSettings("UTC", 0)
	m := newMeter(st, s)
	week := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	initial := addTariff(t, st, week, rubT(0))
	now := week.Add(8 * 24 * time.Hour)
	addTariff(t, st, now.Add(-time.Hour), rubT(5))
	require.NoError(t, st.ResetCounter(week))
	for d := 0; d < 7; d++ {
		require.NoError(t, st.AddEnergy(week.Add(time.Duration(d)*24*time.Hour), cpuRow("", 100, 0), true))
	}
	n, err := m.DeleteTariff(initial.ID, now)
	require.NoError(t, err)
	require.Equal(t, 7, n)
	got := between(t, st, week, now)
	require.Len(t, got, 1)
	require.InDelta(t, 700, got["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 3.5, got["cpu/RUB"].Cost, 1e-12)
	c, err := st.Counter()
	require.NoError(t, err)
	require.InDelta(t, 3.5, rowsByKey(c.Rows)["cpu/RUB"].Cost, 1e-12)
}

func TestDeleteTariff_CurrentMakesPreviousCurrent(t *testing.T) {
	st := openStore(t)
	d := *testSettings("UTC", 5)
	mgr, err := settings.NewManager(st, d)
	require.NoError(t, err)
	m := energy.NewMeter(st, mgr.Get)
	m.SetTariffApplier(mgr.ApplyTariff)
	h := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	require.NoError(t, m.SeedTariff(h))
	next := mgr.Get()
	next.Energy.Currency, next.Energy.PriceDay = "EUR", 0.3
	_, err = mgr.Update(next)
	require.NoError(t, err)
	list, err := m.Tariffs()
	require.NoError(t, err)
	require.Len(t, list, 2)
	cur := list[0]

	require.NoError(t, st.ResetCounter(h))
	require.NoError(t, st.AddEnergy(h, cpuRow("RUB", 100, 0.5), true))
	since := cur.EnteredAt
	hr := since.UTC().Truncate(time.Hour).Add(time.Hour)
	require.NoError(t, st.AddEnergy(hr, cpuRow("EUR", 100, 0.03), true))
	before, err := m.CounterView()
	require.NoError(t, err)

	n, err := m.DeleteTariff(cur.ID, hr.Add(2*time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, rubT(5), mgr.Get().Energy.Tariff())
	list, err = m.Tariffs()
	require.NoError(t, err)
	require.Len(t, list, 1)

	after, err := m.CounterView()
	require.NoError(t, err)
	require.InDelta(t, before.Cost["RUB"]+0.5, after.Cost["RUB"], 1e-12)
	require.InDelta(t, before.Cost["EUR"]-0.03, after.Cost["EUR"], 1e-12)

	mgr2, err := settings.NewManager(st, settings.Defaults(config.Config{}))
	require.NoError(t, err)
	require.Equal(t, rubT(5), mgr2.Get().Energy.Tariff())

	t0 := hr.Add(3 * time.Hour)
	require.NoError(t, m.Add(t0, breakdown()))
	require.NoError(t, m.Add(t0.Add(2*time.Second), breakdown()))
	got := between(t, st, t0, t0.Add(time.Hour))
	require.Contains(t, got, "cpu/RUB")
	require.NotContains(t, got, "cpu/EUR")
}

func TestDeleteTariff_Errors(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 5))
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	_, err := m.DeleteTariff(7, now)
	require.ErrorIs(t, err, store.ErrTariffNotFound)
	require.NoError(t, m.SeedTariff(now))
	list, err := m.Tariffs()
	require.NoError(t, err)
	_, err = m.DeleteTariff(list[0].ID, now)
	require.ErrorIs(t, err, store.ErrLastTariff)
}

func TestDeleteTariff_OldestTwiceRepricesAllHoursBeforeNext(t *testing.T) {
	st := openStore(t)
	m := newMeter(st, testSettings("UTC", 0))
	at := func(h int) time.Time { return time.Date(2026, 10, 20, h, 0, 0, 0, time.UTC) }
	initial := addTariff(t, st, at(8), rubT(0))
	b := addTariff(t, st, at(10), rubT(5))
	addTariff(t, st, at(12), rubT(7))
	for h := 8; h < 10; h++ {
		require.NoError(t, st.AddEnergy(at(h), cpuRow("", 100, 0), false))
	}
	for h := 10; h < 12; h++ {
		require.NoError(t, st.AddEnergy(at(h), cpuRow("RUB", 100, 0.5), false))
	}
	now := at(13).Add(30 * time.Minute)

	n, err := m.DeleteTariff(initial.ID, now)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.InDelta(t, 0.5, between(t, st, at(8), at(9))["cpu/RUB"].Cost, 1e-12)

	n, err = m.DeleteTariff(b.ID, now)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	for h := 8; h < 12; h++ {
		got := between(t, st, at(h), at(h+1))
		require.Len(t, got, 1)
		require.InDelta(t, 0.7, got["cpu/RUB"].Cost, 1e-12, "hour %d", h)
	}
}

func TestDeleteTariff_ConcurrentWithUpdateKeepsHistoryAndSettingsInSync(t *testing.T) {
	st := openStore(t)
	mgr, err := settings.NewManager(st, *testSettings("UTC", 1))
	require.NoError(t, err)
	m := energy.NewMeter(st, mgr.Get)
	m.SetTariffApplier(mgr.ApplyTariff)
	require.NoError(t, m.SeedTariff(time.Now().Add(-time.Hour)))

	price := 1.0
	update := func() {
		price++
		next := mgr.Get()
		next.Energy.PriceDay = price
		_, err := mgr.Update(next)
		require.NoError(t, err)
	}
	update()
	for range 200 {
		list, err := m.Tariffs()
		require.NoError(t, err)
		var wg sync.WaitGroup
		var delErr error
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, delErr = m.DeleteTariff(list[0].ID, time.Now())
		}()
		update()
		wg.Wait()
		require.NoError(t, delErr)

		list, err = m.Tariffs()
		require.NoError(t, err)
		require.Equal(t, list[0].Tariff, mgr.Get().Energy.Tariff())
		saved, err := settings.NewManager(st, settings.Defaults(config.Config{}))
		require.NoError(t, err)
		require.Equal(t, list[0].Tariff, saved.Get().Energy.Tariff())
	}
}
