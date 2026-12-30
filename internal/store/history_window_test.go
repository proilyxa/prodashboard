package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/stretchr/testify/require"
)

func TestAdaptiveHistoryPreservesEdgesNullWeightsAndTail(t *testing.T) {
	s, err := Open(":memory:")
	require.NoError(t, err)
	defer s.Close()
	base := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, row := range []struct {
		sec        int
		cpu, watts float64
	}{
		{0, 1000, 1000}, {10, 10, -1}, {20, 20, 10}, {60, 30, -1}, {70, 40, 20}, {80, 50, -1}, {120, 60, 40}, {130, 70, 80}, {140, 1000, 1000},
	} {
		var watts *float64
		if row.watts >= 0 {
			v := row.watts
			watts = &v
		}
		snap := metrics.Snapshot{Time: base.Add(time.Duration(row.sec) * time.Second), CPU: &metrics.CPU{UsagePercent: row.cpu}, GPUs: []gpu.GPU{{Key: "card", Watts: watts}}}
		if watts != nil {
			snap.Power = &metrics.Power{CPUWatts: *watts}
		}
		require.NoError(t, s.Insert(snap))
	}
	from, to := base.Add(10*time.Second), base.Add(130*time.Second)
	raw, err := s.History(from, to, 1)
	require.NoError(t, err)
	rawGPU, err := s.GPUHistory(from, to, 1)
	require.NoError(t, err)
	require.NoError(t, s.Rollup(base.Add(180*time.Second)))
	window, err := s.historyWindow(from.UnixNano(), to.UnixNano(), 1, "samples", "samples_1m")
	require.NoError(t, err)
	require.Equal(t, base.Add(time.Minute).UnixNano(), window.from)
	require.Equal(t, base.Add(2*time.Minute).UnixNano(), window.to)
	got, err := s.History(from, to, 1)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, raw[0].Time, got[0].Time)
	require.InDelta(t, 40, got[0].CPUPercent, 1e-9)
	require.Equal(t, raw[0].CPUPercentMax, got[0].CPUPercentMax)
	require.InDelta(t, 37.5, *got[0].CPUWatts, 1e-9)
	require.Equal(t, raw[0].CPUWattsMax, got[0].CPUWattsMax)
	require.Nil(t, got[0].NetRx)
	gotGPU, err := s.GPUHistory(from, to, 1)
	require.NoError(t, err)
	require.Len(t, gotGPU, 1)
	require.Len(t, gotGPU[0].Points, 1)
	require.Equal(t, rawGPU[0].Points[0].Time, gotGPU[0].Points[0].Time)
	require.InDelta(t, *rawGPU[0].Points[0].Watts, *gotGPU[0].Points[0].Watts, 1e-9)
	require.Equal(t, rawGPU[0].Points[0].WattsMax, gotGPU[0].Points[0].WattsMax)
	short, err := s.History(from, base.Add(30*time.Second), 600)
	require.NoError(t, err)
	require.Len(t, short, 2)
	require.Equal(t, from, short[0].Time)
}

func TestRollupUpgradesRetainedLegacyWeights(t *testing.T) {
	s, err := Open(":memory:")
	require.NoError(t, err)
	defer s.Close()
	base := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, sec := range []int{20, 70, 130} {
		require.NoError(t, s.Insert(metrics.Snapshot{Time: base.Add(time.Duration(sec) * time.Second), CPU: &metrics.CPU{UsagePercent: 20}}))
	}
	require.NoError(t, s.Rollup(base.Add(3*time.Minute)))
	_, err = s.db.Exec(`UPDATE samples_1m SET weights=NULL`)
	require.NoError(t, err)
	_, err = s.db.Exec(`UPDATE samples_1m SET n=30,cpu_percent_avg=80 WHERE ts=?`, base.UnixNano())
	require.NoError(t, err)
	require.NoError(t, s.Rollup(base.Add(4*time.Minute)))
	var n int
	require.NoError(t, s.db.QueryRow(`SELECT n FROM samples_1m WHERE ts=?`, base.UnixNano()).Scan(&n))
	require.Equal(t, 30, n)
	require.NoError(t, s.db.QueryRow(`SELECT COUNT(*) FROM samples_1m WHERE weights IS NOT NULL`).Scan(&n))
	require.Equal(t, 2, n)
	require.NoError(t, s.Rollup(base.Add(5*time.Minute)))
}

func TestOpenLegacyRollupKeepsDataAndAddsMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(schema)
	require.NoError(t, err)
	for _, migration := range migrations {
		if !strings.Contains(migration, "weights") {
			_, err = db.Exec(migration)
			require.NoError(t, err)
		}
	}
	base := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	_, err = db.Exec(`INSERT INTO samples(ts,cpu_percent) VALUES (?,10),(?,20),(?,30)`, base.UnixNano(), base.Add(time.Minute).UnixNano(), base.Add(2*time.Minute).UnixNano())
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO samples_1m(ts,n,cpu_percent_avg,cpu_percent_max) VALUES (?,1,10,10),(?,1,20,20),(?,1,30,30)`, base.UnixNano(), base.Add(time.Minute).UnixNano(), base.Add(2*time.Minute).UnixNano())
	require.NoError(t, err)
	require.NoError(t, db.Close())
	s, err := Open(path)
	require.NoError(t, err)
	before, err := s.History(base, base.Add(3*time.Minute), 1)
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.Equal(t, 20.0, before[0].CPUPercent)
	require.NoError(t, s.Rollup(base.Add(3*time.Minute)))
	require.NoError(t, s.Close())
	s, err = Open(path)
	require.NoError(t, err)
	defer s.Close()
	after, err := s.History(base, base.Add(3*time.Minute), 1)
	require.NoError(t, err)
	require.Len(t, after, 1)
	require.Equal(t, before[0].CPUPercent, after[0].CPUPercent)
	require.Equal(t, before[0].CPUPercentMax, after[0].CPUPercentMax)
	require.Equal(t, before[0].Time, after[0].Time)
}
