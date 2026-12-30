package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/store"
)

func TestRepair_DropsCounterGlitches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := store.Open(path)
	require.NoError(t, err)
	require.NoError(t, s.Close())

	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	exec := func(q string, args ...any) {
		_, err := db.Exec(q, args...)
		require.NoError(t, err)
	}
	min0 := time.Date(2026, 12, 26, 16, 44, 0, 0, time.UTC)
	raw := func(at time.Time, cpu, gpu float64) {
		exec(`INSERT INTO samples(ts, cpu_percent, cpu_watts, mem_percent, gpu_watts, disk_watts, total_watts) VALUES (?, 5, ?, 50, ?, 6, ?)`,
			at.UnixNano(), cpu, gpu, cpu+gpu+6)
		exec(`INSERT INTO gpu_samples(ts, card_key, name, source, watts, temp) VALUES (?, 'host#0', 'iGPU', 'host', ?, 46)`, at.UnixNano(), gpu)
	}
	raw(min0.Add(10*time.Second), 20, 1)
	raw(min0.Add(70*time.Second), 20, 1)
	raw(min0.Add(77*time.Second), 0, 34089.9)
	old := min0.Add(-time.Hour)
	exec(`INSERT INTO samples_1m(ts, n, weights, cpu_percent_avg, cpu_percent_max, mem_percent_avg, mem_percent_max, cpu_watts_avg, cpu_watts_max, gpu_watts_avg, gpu_watts_max, disk_watts_avg, disk_watts_max, total_watts_avg, total_watts_max)
		VALUES (?, 30, '[30,30,30,30,30,30,30,30,0]', 5, 5, 50, 50, 20, 20, 1144, 34334, 6, 6, 1170, 34340)`, old.UnixNano())
	exec(`INSERT INTO gpu_samples_1m(ts, card_key, name, source, n, watts_avg, watts_max, temp_avg, temp_max) VALUES (?, 'host#0', 'iGPU', 'host', 30, 1144, 34334, 46, 46)`, old.UnixNano())
	exec(`PRAGMA user_version = 0`)
	require.NoError(t, db.Close())

	s, err = store.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	check := func() {
		points, err := s.History(old.Add(-time.Minute), min0.Add(5*time.Minute), 600)
		require.NoError(t, err)
		require.NotEmpty(t, points)
		seen := 0
		for _, p := range points {
			if p.TotalWattsMax != nil {
				seen++
				require.InDelta(t, 27, *p.TotalWattsMax, 1e-6)
				require.InDelta(t, 20, *p.CPUWatts, 1e-6)
			}
		}
		require.GreaterOrEqual(t, seen, 2)
		series, err := s.GPUHistory(old.Add(-time.Minute), min0.Add(5*time.Minute), 600)
		require.NoError(t, err)
		require.Len(t, series, 1)
		for _, p := range series[0].Points {
			if p.WattsMax != nil {
				require.InDelta(t, 1, *p.WattsMax, 1e-6)
			}
			require.InDelta(t, 46, *p.Temp, 1e-6)
		}
	}
	check()
	require.NoError(t, s.Rollup(min0.Add(10*time.Minute)))
	check()
}
