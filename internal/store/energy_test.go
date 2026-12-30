package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/store"
)

func rowsByKey(rows []store.EnergyRow) map[string]store.EnergyRow {
	out := map[string]store.EnergyRow{}
	for _, r := range rows {
		out[r.Component+"/"+r.Currency] = r
	}
	return out
}

func TestAddEnergy_UpsertAddsPerHourComponentCurrency(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{
		{Component: "cpu", Currency: "RUB", Wh: 10, Cost: 0.05},
		{Component: "disks", Currency: "", Wh: 2},
	}, false))
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 5, Cost: 0.025}}, false))
	require.NoError(t, s.AddEnergy(h.Add(time.Hour), []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 100, Cost: 1}}, false))

	got := rowsByKey(mustBetween(t, s, h, h.Add(time.Hour)))
	require.Len(t, got, 2)
	require.InDelta(t, 15, got["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 0.075, got["cpu/RUB"].Cost, 1e-9)
	require.InDelta(t, 2, got["disks/"].Wh, 1e-9)

	got = rowsByKey(mustBetween(t, s, h, h.Add(2*time.Hour)))
	require.InDelta(t, 115, got["cpu/RUB"].Wh, 1e-9)

	first, ok, err := s.EarliestEnergyHour()
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, first.Equal(h))
}

func mustBetween(t *testing.T, s *store.Store, from, to time.Time) []store.EnergyRow {
	t.Helper()
	rows, err := s.EnergyBetween(from, to)
	require.NoError(t, err)
	return rows
}

func TestEarliestEnergyHour_EmptyIsNotOK(t *testing.T) {
	s := openStore(t)
	_, ok, err := s.EarliestEnergyHour()
	require.NoError(t, err)
	require.False(t, ok)
}

func TestCounter_AccumulatesOnlyWithFlagAndResets(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 10, 29, 14, 0, 0, 0, time.UTC)
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 10, Cost: 1}}, true))
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 10, Cost: 1}}, true))
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 99, Cost: 9}}, false))

	c, err := s.Counter()
	require.NoError(t, err)
	got := rowsByKey(c.Rows)
	require.InDelta(t, 20, got["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 2, got["cpu/RUB"].Cost, 1e-9)

	at := time.Date(2026, 10, 29, 15, 4, 5, 0, time.UTC)
	require.NoError(t, s.ResetCounter(at))
	c, err = s.Counter()
	require.NoError(t, err)
	require.Empty(t, c.Rows)
	require.True(t, c.ResetAt.Equal(at))
	require.InDelta(t, 119, rowsByKey(mustBetween(t, s, h, h.Add(time.Hour)))["cpu/RUB"].Wh, 1e-9)
}

func TestCounter_SurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := store.Open(path)
	require.NoError(t, err)
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	require.NoError(t, s.ResetCounter(at))
	require.NoError(t, s.AddEnergy(at, []store.EnergyRow{{Component: "cpu", Currency: "EUR", Wh: 7, Cost: 0.1}}, true))
	require.NoError(t, s.Close())

	s, err = store.Open(path)
	require.NoError(t, err)
	defer s.Close()
	c, err := s.Counter()
	require.NoError(t, err)
	require.True(t, c.ResetAt.Equal(at))
	require.InDelta(t, 7, rowsByKey(c.Rows)["cpu/EUR"].Wh, 1e-9)
}

func TestCloseMonth_OnceNoDuplicates(t *testing.T) {
	s := openStore(t)
	closed, err := s.MonthClosed("2026-09")
	require.NoError(t, err)
	require.False(t, closed)

	at := time.Date(2026, 10, 1, 0, 5, 0, 0, time.UTC)
	rows := []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1000, Cost: 6.5}, {Component: "other", Currency: "", Wh: 50}}
	require.NoError(t, s.CloseMonth("2026-09", rows, at, false))
	require.NoError(t, s.CloseMonth("2026-09", []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1}}, at.Add(time.Hour), false))

	closed, err = s.MonthClosed("2026-09")
	require.NoError(t, err)
	require.True(t, closed)

	months, err := s.Months()
	require.NoError(t, err)
	require.Len(t, months, 1)
	require.Equal(t, "2026-09", months[0].Month)
	require.True(t, months[0].ClosedAt.Equal(at))
	got := rowsByKey(months[0].Rows)
	require.Len(t, got, 2)
	require.InDelta(t, 1000, got["cpu/RUB"].Wh, 1e-9)
	require.InDelta(t, 6.5, got["cpu/RUB"].Cost, 1e-9)
}

func TestMonths_NewestFirst(t *testing.T) {
	s := openStore(t)
	at := time.Date(2026, 10, 1, 0, 5, 0, 0, time.UTC)
	for _, m := range []string{"2026-08", "2026-09", "2025-12"} {
		require.NoError(t, s.CloseMonth(m, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1}}, at, false))
	}
	months, err := s.Months()
	require.NoError(t, err)
	require.Equal(t, []string{"2026-09", "2026-08", "2025-12"}, []string{months[0].Month, months[1].Month, months[2].Month})
}

func TestPruneTiers_NeverDeletesMonthJournal(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 10}}, true))
	require.NoError(t, s.CloseMonth("2026-09", []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 10}}, h, false))

	far := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, s.PruneTiers(far, far, far))

	months, err := s.Months()
	require.NoError(t, err)
	require.Len(t, months, 1)
	require.Empty(t, mustBetween(t, s, h, h.Add(time.Hour)))
	c, err := s.Counter()
	require.NoError(t, err)
	require.Len(t, c.Rows, 1)
}

func TestBackfillEnergy_OnlyIntoEmptyHourly(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	hours := []store.EnergyHour{
		{Hour: h, Rows: []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 30, Cost: 0.2}}},
		{Hour: h.Add(time.Hour), Rows: []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 40, Cost: 0.3}}},
	}
	done, err := s.BackfillEnergy(hours)
	require.NoError(t, err)
	require.True(t, done)
	require.InDelta(t, 70, rowsByKey(mustBetween(t, s, h, h.Add(2*time.Hour)))["cpu/RUB"].Wh, 1e-9)

	done, err = s.BackfillEnergy(hours)
	require.NoError(t, err)
	require.False(t, done)
	require.InDelta(t, 70, rowsByKey(mustBetween(t, s, h, h.Add(2*time.Hour)))["cpu/RUB"].Wh, 1e-9)

	c, err := s.Counter()
	require.NoError(t, err)
	require.Empty(t, c.Rows)
}

func TestScanCPUWatts_InOrderSkippingNull(t *testing.T) {
	s := openStore(t)
	t0 := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(fullSnap(t0.Add(2*time.Second), 1, 0, 1, 20)))
	require.NoError(t, s.Insert(fullSnap(t0, 1, 0, 1, 10)))
	require.NoError(t, s.Insert(fullSnap(t0.Add(4*time.Second), 1, 0, 1, -1)))
	require.NoError(t, s.Insert(metrics.Snapshot{Time: t0.Add(6 * time.Second), Power: &metrics.Power{CPUWatts: 30}}))

	var ts []time.Time
	var ws []float64
	require.NoError(t, s.ScanCPUWatts(func(at time.Time, w float64) {
		ts = append(ts, at)
		ws = append(ws, w)
	}))
	require.Equal(t, []float64{10, 20, 30}, ws)
	require.True(t, ts[0].Equal(t0))
	require.True(t, ts[2].Equal(t0.Add(6*time.Second)))
}

func TestCloseMonth_PartialFlagStored(t *testing.T) {
	s := openStore(t)
	at := time.Date(2026, 10, 1, 0, 5, 0, 0, time.UTC)
	require.NoError(t, s.CloseMonth("2026-09", []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1}}, at, true))
	require.NoError(t, s.CloseMonth("2026-08", []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1}}, at, false))
	months, err := s.Months()
	require.NoError(t, err)
	require.Len(t, months, 2)
	require.True(t, months[0].Partial)
	require.False(t, months[1].Partial)
}

func TestOpen_MigratesMonthJournalKeepingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE energy_monthly (
		month TEXT NOT NULL, component TEXT NOT NULL, currency TEXT NOT NULL,
		wh REAL NOT NULL DEFAULT 0, cost REAL NOT NULL DEFAULT 0, closed_at INTEGER NOT NULL,
		PRIMARY KEY (month, component, currency));
		INSERT INTO energy_monthly VALUES ('2026-09', 'cpu', 'RUB', 1234, 8, 1790000000);`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	s, err := store.Open(path)
	require.NoError(t, err)
	defer s.Close()
	months, err := s.Months()
	require.NoError(t, err)
	require.Len(t, months, 1)
	require.Equal(t, "2026-09", months[0].Month)
	require.False(t, months[0].Partial)
	require.InDelta(t, 1234, months[0].Rows[0].Wh, 1e-9)

	require.NoError(t, s.CloseMonth("2026-10", []store.EnergyRow{{Component: "cpu", Currency: "RUB", Wh: 1}},
		time.Date(2026, 11, 1, 0, 5, 0, 0, time.UTC), true))
	months, err = s.Months()
	require.NoError(t, err)
	require.True(t, months[0].Partial)
}

func TestFirstEnergyHour_WithinRange(t *testing.T) {
	s := openStore(t)
	h := time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.AddEnergy(h, []store.EnergyRow{{Component: "cpu", Wh: 1}}, false))
	require.NoError(t, s.AddEnergy(h.Add(48*time.Hour), []store.EnergyRow{{Component: "cpu", Wh: 1}}, false))
	first, ok, err := s.FirstEnergyHour(h.Add(time.Hour), h.Add(72*time.Hour))
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, first.Equal(h.Add(48*time.Hour)))
	_, ok, err = s.FirstEnergyHour(h.Add(time.Hour), h.Add(2*time.Hour))
	require.NoError(t, err)
	require.False(t, ok)
}
