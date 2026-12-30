package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

func rub(price float64) settings.Tariff {
	return settings.Tariff{Currency: "RUB", PriceDay: price, NightStart: "23:00", NightEnd: "07:00"}
}

func eur(price float64) settings.Tariff {
	return settings.Tariff{Currency: "EUR", PriceDay: price, NightStart: "23:00", NightEnd: "07:00"}
}

func mustAddTariff(t *testing.T, s *store.Store, at time.Time, tr settings.Tariff) store.Tariff {
	t.Helper()
	got, err := s.AddTariff(store.Tariff{EnteredAt: at, Tariff: tr})
	require.NoError(t, err)
	require.NotZero(t, got.ID)
	return got
}

func TestTariffs_NewestFirstWithAllFields(t *testing.T) {
	s := openStore(t)
	t1 := time.Date(2026, 10, 1, 8, 0, 0, 123, time.UTC)
	t2 := time.Date(2026, 10, 5, 9, 30, 0, 0, time.UTC)
	two := settings.Tariff{Currency: "USD", PriceDay: 0.2, TwoZone: true, PriceNight: 0.1, NightStart: "22:00", NightEnd: "06:00"}
	b := mustAddTariff(t, s, t2, two)
	a := mustAddTariff(t, s, t1, rub(5))

	got, err := s.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, b.ID, got[0].ID)
	require.True(t, got[0].EnteredAt.Equal(t2))
	require.Equal(t, two, got[0].Tariff)
	require.Equal(t, a.ID, got[1].ID)
	require.True(t, got[1].EnteredAt.Equal(t1))
	require.Equal(t, rub(5), got[1].Tariff)
}

func TestSeedTariff_OnlyIntoEmptyHistory(t *testing.T) {
	s := openStore(t)
	at := time.Date(2026, 9, 3, 14, 0, 0, 0, time.UTC)
	done, err := s.SeedTariff(rub(5), at)
	require.NoError(t, err)
	require.True(t, done)
	done, err = s.SeedTariff(rub(7), at.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, done)

	got, err := s.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, rub(5), got[0].Tariff)
	require.True(t, got[0].EnteredAt.Equal(at))
}

func TestSaveSettingsWithTariff_SettingsAndRecordTogether(t *testing.T) {
	s := openStore(t)
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.SaveSettingsWithTariff([]byte(`{"x":1}`), eur(0.3), at))
	data, ok, err := s.LoadSettings()
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, `{"x":1}`, string(data))
	got, err := s.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, eur(0.3), got[0].Tariff)
	require.True(t, got[0].EnteredAt.Equal(at))
}

func TestLatestClosedMonth(t *testing.T) {
	s := openStore(t)
	_, ok, err := s.LatestClosedMonth()
	require.NoError(t, err)
	require.False(t, ok)
	row := []store.EnergyRow{{Component: "cpu", Wh: 1}}
	require.NoError(t, s.CloseMonth("2026-08", row, time.Now(), false))
	require.NoError(t, s.CloseMonth("2026-09", row, time.Now(), false))
	m, ok, err := s.LatestClosedMonth()
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "2026-09", m)
}

func noTariff(time.Time) (float64, string) { return 0, "" }

func TestDeleteTariff_NotFoundAndOnlyRecord(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	_, err := s.DeleteTariffAndReprice(42, noTariff, time.Time{}, now, nil)
	require.ErrorIs(t, err, store.ErrTariffNotFound)

	only := mustAddTariff(t, s, now.Add(-time.Hour), rub(5))
	_, err = s.DeleteTariffAndReprice(only.ID, noTariff, time.Time{}, now, nil)
	require.ErrorIs(t, err, store.ErrLastTariff)
	got, err := s.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 1)
}

func counterByKey(t *testing.T, s *store.Store) map[string]store.EnergyRow {
	t.Helper()
	c, err := s.Counter()
	require.NoError(t, err)
	return rowsByKey(c.Rows)
}

func TestDeleteTariff_RepricesWindowByPredecessorAndAdjustsCounter(t *testing.T) {
	s := openStore(t)
	day := func(h, m int) time.Time { return time.Date(2026, 10, 10, h, m, 0, 0, time.UTC) }
	mustAddTariff(t, s, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), rub(5))
	b := mustAddTariff(t, s, day(10, 30), eur(0.3))
	mustAddTariff(t, s, day(13, 0), rub(6))

	add := func(h time.Time, counter bool, rows ...store.EnergyRow) {
		require.NoError(t, s.AddEnergy(h, rows, counter))
	}
	add(day(9, 0), false, store.EnergyRow{Component: "cpu", Currency: "RUB", Wh: 100, Cost: 0.5})
	add(day(10, 0), false,
		store.EnergyRow{Component: "cpu", Currency: "RUB", Wh: 50, Cost: 0.25},
		store.EnergyRow{Component: "cpu", Currency: "EUR", Wh: 50, Cost: 0.015})
	add(day(11, 0), false, store.EnergyRow{Component: "cpu", Currency: "EUR", Wh: 50, Cost: 0.015})
	require.NoError(t, s.ResetCounter(day(11, 30)))
	add(day(11, 0), true, store.EnergyRow{Component: "cpu", Currency: "EUR", Wh: 50, Cost: 0.015})
	add(day(12, 0), true, store.EnergyRow{Component: "disks", Currency: "EUR", Wh: 10, Cost: 0.003})
	add(day(13, 0), true, store.EnergyRow{Component: "cpu", Currency: "RUB", Wh: 100, Cost: 0.6})

	var asked []time.Time
	reprice := func(at time.Time) (float64, string) {
		asked = append(asked, at)
		return 5, "RUB"
	}
	n, err := s.DeleteTariffAndReprice(b.ID, reprice, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), day(14, 30), nil)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.True(t, slices.ContainsFunc(asked, day(10, 45).Equal))

	hour := func(h int) map[string]store.EnergyRow { return rowsByKey(mustBetween(t, s, day(h, 0), day(h+1, 0))) }
	require.InDelta(t, 0.5, hour(9)["cpu/RUB"].Cost, 1e-12)
	h10 := hour(10)
	require.Len(t, h10, 1)
	require.InDelta(t, 100, h10["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.5, h10["cpu/RUB"].Cost, 1e-12)
	h11 := hour(11)
	require.Len(t, h11, 1)
	require.InDelta(t, 100, h11["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.5, h11["cpu/RUB"].Cost, 1e-12)
	require.InDelta(t, 0.05, hour(12)["disks/RUB"].Cost, 1e-12)
	require.InDelta(t, 0.6, hour(13)["cpu/RUB"].Cost, 1e-12)

	c := counterByKey(t, s)
	require.InDelta(t, 0, c["cpu/EUR"].Wh, 1e-9)
	require.InDelta(t, 0, c["cpu/EUR"].Cost, 1e-12)
	require.InDelta(t, 150, c["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.85, c["cpu/RUB"].Cost, 1e-12)
	require.InDelta(t, 0, c["disks/EUR"].Cost, 1e-12)
	require.InDelta(t, 0.05, c["disks/RUB"].Cost, 1e-12)

	got, err := s.Tariffs()
	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, tr := range got {
		require.NotEqual(t, b.ID, tr.ID)
	}
}

func TestDeleteTariff_LatestUpToNowSkipsBeforeOpenFromAndSavesSettings(t *testing.T) {
	s := openStore(t)
	mustAddTariff(t, s, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), rub(5))
	mustAddTariff(t, s, time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC), eur(0.3))
	openFrom := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	sep := time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)
	cur := time.Date(2026, 10, 30, 14, 0, 0, 0, time.UTC)
	require.NoError(t, s.AddEnergy(sep, []store.EnergyRow{{Component: "cpu", Currency: "EUR", Wh: 100, Cost: 0.03}}, false))
	require.NoError(t, s.AddEnergy(cur, []store.EnergyRow{{Component: "cpu", Currency: "EUR", Wh: 40, Cost: 0.02}}, false))
	b2 := mustAddTariff(t, s, cur.Add(20*time.Minute), eur(0.5))

	n, err := s.DeleteTariffAndReprice(b2.ID, func(time.Time) (float64, string) { return 0.3, "EUR" },
		openFrom, cur.Add(40*time.Minute), []byte(`{"y":2}`))
	require.NoError(t, err)
	require.Equal(t, 1, n)
	h := rowsByKey(mustBetween(t, s, cur, cur.Add(time.Hour)))
	require.InDelta(t, 40, h["cpu/EUR"].Wh, 1e-9)
	require.InDelta(t, 40*0.3/1000, h["cpu/EUR"].Cost, 1e-12)
	require.InDelta(t, 0.03, rowsByKey(mustBetween(t, s, sep, sep.Add(time.Hour)))["cpu/EUR"].Cost, 1e-12)
	data, _, err := s.LoadSettings()
	require.NoError(t, err)
	require.Equal(t, `{"y":2}`, string(data))
}

func TestDeleteTariff_NoPredecessorLeavesHoursWithoutCost(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	a := mustAddTariff(t, s, h, eur(0.3))
	mustAddTariff(t, s, h.Add(2*time.Hour), rub(5))
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "EUR", Wh: 100, Cost: 0.03}}, false))
	n, err := s.DeleteTariffAndReprice(a.ID, noTariff, time.Time{}, h.Add(3*time.Hour), nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got := rowsByKey(mustBetween(t, s, h, h.Add(time.Hour)))
	require.Len(t, got, 1)
	require.InDelta(t, 100, got["cpu/"].Wh, 1e-9)
	require.InDelta(t, 0, got["cpu/"].Cost, 1e-12)
}

func TestDeleteTariff_BoundaryHourWeightedByRecordedPower(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 10, 29, 21, 0, 0, 0, time.UTC)
	mustAddTariff(t, s, h.Add(42*time.Minute), rub(0))
	d := mustAddTariff(t, s, h.Add(50*time.Minute), rub(6.5))
	total := 10.0
	for m := 42; m < 60; m++ {
		require.NoError(t, s.Insert(metrics.Snapshot{Time: h.Add(time.Duration(m) * time.Minute),
			PowerBreakdown: &metrics.PowerBreakdown{TotalWatts: total, Components: []metrics.PowerComponent{{Key: "other", Watts: total}}}}))
	}
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "other", Currency: "RUB", Wh: 36, Cost: 0.1}}, false))

	reprice := func(at time.Time) (float64, string) {
		if at.Before(h.Add(50 * time.Minute)) {
			return 5, "RUB"
		}
		return 0, ""
	}
	n, err := s.DeleteTariffAndReprice(d.ID, reprice, time.Time{}, h.Add(90*time.Minute), nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got := rowsByKey(mustBetween(t, s, h, h.Add(time.Hour)))
	require.InDelta(t, 36*8.0/18, got["other/RUB"].Wh, 1e-9)
	require.InDelta(t, 16*5.0/1000, got["other/RUB"].Cost, 1e-12)
	require.InDelta(t, 20, got["other/"].Wh, 1e-9)
}

func TestDeleteTariff_BoundaryHourOutsidePartsKeepOwnTariff(t *testing.T) {
	s := openStore(t)
	at := func(h, m int) time.Time { return time.Date(2026, 10, 10, h, m, 0, 0, time.UTC) }
	mustAddTariff(t, s, at(0, 0), rub(5))
	x := mustAddTariff(t, s, at(12, 20), rub(500))
	mustAddTariff(t, s, at(12, 25), rub(5))
	require.NoError(t, s.ResetCounter(at(11, 0)))
	old := (100.0*20/60*5 + 100.0*5/60*500 + 100.0*35/60*5) / 1000
	require.NoError(t, s.AddEnergy(at(12, 0), []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 100, Cost: old}}, true))

	n, err := s.DeleteTariffAndReprice(x.ID, func(time.Time) (float64, string) { return 5, "RUB" }, time.Time{}, at(13, 30), nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	h := rowsByKey(mustBetween(t, s, at(12, 0), at(13, 0)))
	require.Len(t, h, 1)
	require.InDelta(t, 100, h["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.5, h["cpu/RUB"].Cost, 1e-9)
	c := counterByKey(t, s)
	require.InDelta(t, 100, c["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.5, c["cpu/RUB"].Cost, 1e-9)
}
