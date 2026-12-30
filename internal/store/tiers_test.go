package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

var _ settings.Persister = (*store.Store)(nil)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func fullSnap(ts time.Time, cpu, temp, mem, watts float64) metrics.Snapshot {
	snap := metrics.Snapshot{
		Time:  ts,
		CPU:   &metrics.CPU{UsagePercent: cpu},
		Temps: &metrics.Temps{CPUCelsius: temp},
		Mem:   &metrics.Mem{UsedPercent: mem},
	}
	if watts >= 0 {
		snap.Power = &metrics.Power{CPUWatts: watts}
	}
	return snap
}

func rawLeft(t *testing.T, s *store.Store) int64 {
	t.Helper()
	n, err := s.Prune(time.Unix(0, 1<<62))
	require.NoError(t, err)
	return n
}

func TestSettings_RoundTrip(t *testing.T) {
	s := openStore(t)
	_, ok, err := s.LoadSettings()
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, s.SaveSettings([]byte(`{"a":1}`)))
	require.NoError(t, s.SaveSettings([]byte(`{"a":2}`)))
	data, ok, err := s.LoadSettings()
	require.NoError(t, err)
	require.True(t, ok)
	require.JSONEq(t, `{"a":2}`, string(data))
}

func TestSettings_SurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := store.Open(path)
	require.NoError(t, err)
	require.NoError(t, s.SaveSettings([]byte(`{"x":true}`)))
	require.NoError(t, s.Close())

	s2, err := store.Open(path)
	require.NoError(t, err)
	defer s2.Close()
	data, ok, err := s2.LoadSettings()
	require.NoError(t, err)
	require.True(t, ok)
	require.JSONEq(t, `{"x":true}`, string(data))
}

func TestRollup_AvgAndMaxPerCompletedMinute(t *testing.T) {
	s := openStore(t)
	minute := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(fullSnap(minute.Add(5*time.Second), 10, 40, 30, 5)))
	require.NoError(t, s.Insert(fullSnap(minute.Add(25*time.Second), 20, 50, 40, -1)))
	require.NoError(t, s.Insert(fullSnap(minute.Add(45*time.Second), 30, 60, 50, 7)))
	now := minute.Add(90 * time.Second)
	require.NoError(t, s.Insert(fullSnap(now, 99, 99, 99, 99)))

	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(time.Hour), time.Time{}, time.Time{}))

	pts, err := s.History(minute.Add(-time.Hour), now.Add(time.Hour), 600)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	p := pts[0]
	require.Equal(t, minute, p.Time.UTC())
	require.InDelta(t, 20.0, p.CPUPercent, 1e-9)
	require.InDelta(t, 30.0, p.CPUPercentMax, 1e-9)
	require.InDelta(t, 50.0, p.CPUTemp, 1e-9)
	require.InDelta(t, 60.0, p.CPUTempMax, 1e-9)
	require.InDelta(t, 40.0, p.MemPercent, 1e-9)
	require.InDelta(t, 50.0, p.MemPercentMax, 1e-9)
	require.NotNil(t, p.CPUWatts)
	require.InDelta(t, 6.0, *p.CPUWatts, 1e-9)
	require.NotNil(t, p.CPUWattsMax)
	require.InDelta(t, 7.0, *p.CPUWattsMax, 1e-9)
	require.Nil(t, p.NetRx)
}

func TestRollup_IdempotentAndPicksUpLateSamples(t *testing.T) {
	s := openStore(t)
	minute := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	now := minute.Add(2 * time.Minute)
	require.NoError(t, s.Insert(fullSnap(minute.Add(10*time.Second), 10, 40, 30, 5)))
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.Rollup(now))

	require.NoError(t, s.Insert(fullSnap(minute.Add(59*time.Second), 30, 60, 50, 7)))
	require.NoError(t, s.Rollup(now))

	require.NoError(t, s.PruneTiers(now.Add(time.Hour), time.Time{}, time.Time{}))
	pts, err := s.History(minute.Add(-time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	require.InDelta(t, 20.0, pts[0].CPUPercent, 1e-9)
	require.InDelta(t, 30.0, pts[0].CPUPercentMax, 1e-9)
}

func TestRollup_CatchesUpExistingSamples(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	for _, ago := range []time.Duration{6 * 24 * time.Hour, 3 * 24 * time.Hour, time.Hour} {
		require.NoError(t, s.Insert(fullSnap(now.Add(-ago), 10, 40, 30, 5)))
	}
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(time.Hour), time.Time{}, time.Time{}))

	pts, err := s.History(now.Add(-7*24*time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, pts, 3)
}

func TestPruneTiers_DeletesEachTierByItsCutoff(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-20 * 24 * time.Hour).Add(17 * time.Second)
	mid := now.Add(-10 * 24 * time.Hour).Add(17 * time.Second)
	recent := now.Add(-2 * 24 * time.Hour).Add(17 * time.Second)
	for _, ts := range []time.Time{old, mid, recent} {
		require.NoError(t, s.Insert(fullSnap(ts, 10, 40, 30, 5)))
	}
	require.NoError(t, s.Rollup(now))

	require.NoError(t, s.PruneTiers(now.Add(-7*24*time.Hour), now.Add(-15*24*time.Hour), now.Add(-62*24*time.Hour)))

	pts, err := s.History(now.Add(-30*24*time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, pts, 2)
	require.Equal(t, mid.Truncate(time.Minute), pts[0].Time.UTC())
	require.Equal(t, recent.Truncate(time.Minute), pts[1].Time.UTC())

	require.Equal(t, int64(1), rawLeft(t, s))
}

func TestHistory_PeriodBeforeRawDataUsesRollupWithinMaxPoints(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	start := now.Add(-30 * 24 * time.Hour)
	for i := 0; i < 1000; i++ {
		cpu := 10.0
		if i == 500 {
			cpu = 95
		}
		require.NoError(t, s.Insert(fullSnap(start.Add(time.Duration(i)*time.Minute), cpu, 40, 30, 5)))
	}
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(-24*time.Hour), time.Time{}, time.Time{}))
	require.NoError(t, s.Insert(fullSnap(now.Add(-time.Hour), 50, 40, 30, 5)))

	pts, err := s.History(start, start.Add(1000*time.Minute), 100)
	require.NoError(t, err)
	require.NotEmpty(t, pts)
	require.LessOrEqual(t, len(pts), 100)
	peak := 0.0
	for _, p := range pts {
		peak = max(peak, p.CPUPercentMax)
		require.InDelta(t, 40.0, p.CPUTempMax, 1e-9)
		require.InDelta(t, 30.0, p.MemPercentMax, 1e-9)
	}
	require.InDelta(t, 95.0, peak, 1e-9)

	pts, err = s.History(now.Add(-2*time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	require.Equal(t, now.Add(-time.Hour), pts[0].Time.UTC())
}

func TestHistory_RawBucketsCarryTempAndMemMax(t *testing.T) {
	s := openStore(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	for i, v := range []float64{40, 70, 50, 45} {
		require.NoError(t, s.Insert(fullSnap(base.Add(time.Duration(i)*time.Second), 10, v, v-10, 5)))
	}
	pts, err := s.History(base, base.Add(4*time.Second), 1)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	require.InDelta(t, 70.0, pts[0].CPUTempMax, 1e-9)
	require.InDelta(t, 60.0, pts[0].MemPercentMax, 1e-9)
	require.InDelta(t, 51.25, pts[0].CPUTemp, 1e-9)
}

func TestOpen_OldDatabaseKeepsRowsAndRollsUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE samples (ts INTEGER NOT NULL, cpu_percent REAL, cpu_watts REAL, cpu_temp REAL, mem_percent REAL);
		CREATE INDEX idx_samples_ts ON samples(ts);`)
	require.NoError(t, err)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		_, err = db.Exec(`INSERT INTO samples VALUES (?, ?, ?, ?, ?)`,
			base.Add(time.Duration(i)*time.Minute).UnixNano(), 10.0*float64(i+1), 5.0, 40.0, 30.0)
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())

	s, err := store.Open(path)
	require.NoError(t, err)
	defer s.Close()
	pts, err := s.History(base.Add(-time.Minute), base.Add(time.Hour), 600)
	require.NoError(t, err)
	require.Len(t, pts, 3)

	require.NoError(t, s.Rollup(base.Add(time.Hour)))
	require.NoError(t, s.Insert(fullSnap(base.Add(10*time.Minute), 1, 1, 1, 1)))
	require.Equal(t, int64(4), rawLeft(t, s))
}
