package store_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

func fp(v float64) *float64 { return &v }

func powerSnap(ts time.Time, cpu, gpu1, gpu2, disks, other float64) metrics.Snapshot {
	snap := fullSnap(ts, 10, 40, 30, cpu)
	comps := []metrics.PowerComponent{
		{Key: "cpu", Label: "CPU", Watts: cpu},
		{Key: "gpu:vm:9101#0", Label: "A · vm:9101", Watts: gpu1},
		{Key: "gpu:vm:9101#1", Label: "B · vm:9101", Watts: gpu2},
		{Key: "disks", Label: "Disks", Watts: disks, Estimated: true},
	}
	if other > 0 {
		comps = append(comps, metrics.PowerComponent{Key: "other", Label: "Other", Watts: other, Estimated: true})
	}
	pb := &metrics.PowerBreakdown{Components: comps}
	for _, c := range comps {
		pb.TotalWatts += c.Watts
	}
	snap.PowerBreakdown = pb
	return snap
}

func TestInsert_PowerColumnsInHistory(t *testing.T) {
	s := openStore(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(powerSnap(base, 10, 30, 20, 9, 5)))

	pts, err := s.History(base.Add(-time.Minute), base.Add(time.Minute), 600)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	p := pts[0]
	require.InDelta(t, 50.0, *p.GPUWatts, 1e-9)
	require.InDelta(t, 50.0, *p.GPUWattsMax, 1e-9)
	require.InDelta(t, 9.0, *p.DiskWatts, 1e-9)
	require.InDelta(t, 9.0, *p.DiskWattsMax, 1e-9)
	require.InDelta(t, 5.0, *p.OtherWatts, 1e-9)
	require.InDelta(t, 74.0, *p.TotalWatts, 1e-9)
	require.InDelta(t, 74.0, *p.TotalWattsMax, 1e-9)
}

func TestInsert_NoBreakdownMeansNullPower(t *testing.T) {
	s := openStore(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(fullSnap(base, 10, 40, 30, -1)))
	snap := powerSnap(base.Add(time.Second), 10, 30, 20, 9, 0)
	require.NoError(t, s.Insert(snap))

	pts, err := s.History(base.Add(-time.Minute), base.Add(time.Minute), 600)
	require.NoError(t, err)
	require.Len(t, pts, 2)
	require.Nil(t, pts[0].TotalWatts)
	require.Nil(t, pts[0].GPUWatts)
	require.Nil(t, pts[0].DiskWatts)
	require.Nil(t, pts[1].OtherWatts)
	require.NotNil(t, pts[1].TotalWatts)
}

func TestRollup_PowerColumnsAvgAndMax(t *testing.T) {
	s := openStore(t)
	minute := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(powerSnap(minute.Add(10*time.Second), 10, 30, 20, 9, 5)))
	require.NoError(t, s.Insert(powerSnap(minute.Add(40*time.Second), 20, 50, 40, 11, 5)))
	now := minute.Add(2 * time.Minute)
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(time.Hour), time.Time{}, time.Time{}))

	pts, err := s.History(minute.Add(-time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, pts, 1)
	p := pts[0]
	require.InDelta(t, 70.0, *p.GPUWatts, 1e-9)
	require.InDelta(t, 90.0, *p.GPUWattsMax, 1e-9)
	require.InDelta(t, 10.0, *p.DiskWatts, 1e-9)
	require.InDelta(t, 11.0, *p.DiskWattsMax, 1e-9)
	require.InDelta(t, 5.0, *p.OtherWatts, 1e-9)
	require.InDelta(t, 100.0, *p.TotalWatts, 1e-9)
	require.InDelta(t, 126.0, *p.TotalWattsMax, 1e-9)
}

func gpuSnap(ts time.Time, cards ...gpu.GPU) metrics.Snapshot {
	snap := fullSnap(ts, 10, 40, 30, 5)
	snap.GPUs = cards
	return snap
}

func card(key, name string, watts, temp, util float64) gpu.GPU {
	return gpu.GPU{Key: key, Name: name, Source: "vm:9101", Watts: fp(watts), TempCelsius: fp(temp), UtilPercent: fp(util)}
}

func TestGPUHistory_SeriesPerCardWithGaps(t *testing.T) {
	s := openStore(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(gpuSnap(base, card("vm:9101#0", "A", 30, 50, 10), card("vm:9101#1", "A", 20, 45, 5))))
	require.NoError(t, s.Insert(gpuSnap(base.Add(2*time.Second))))
	require.NoError(t, s.Insert(gpuSnap(base.Add(4*time.Second), card("vm:9101#0", "A", 40, 55, 20))))

	series, err := s.GPUHistory(base.Add(-time.Minute), base.Add(time.Minute), 600)
	require.NoError(t, err)
	require.Len(t, series, 2)
	require.Equal(t, "vm:9101#0", series[0].Key)
	require.Equal(t, "A", series[0].Name)
	require.Equal(t, "vm:9101", series[0].Source)
	require.Len(t, series[0].Points, 2)
	require.Equal(t, base, series[0].Points[0].Time.UTC())
	require.Equal(t, base.Add(4*time.Second), series[0].Points[1].Time.UTC())
	require.InDelta(t, 40.0, *series[0].Points[1].Watts, 1e-9)
	require.InDelta(t, 55.0, *series[0].Points[1].Temp, 1e-9)
	require.InDelta(t, 20.0, *series[0].Points[1].Util, 1e-9)
	require.Equal(t, "vm:9101#1", series[1].Key)
	require.Len(t, series[1].Points, 1)
}

func TestGPUHistory_NullMetricStaysNull(t *testing.T) {
	s := openStore(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(gpuSnap(base, gpu.GPU{Key: "vm:9101#0", Name: "Arc", Source: "vm:9101", TempCelsius: fp(50)})))
	series, err := s.GPUHistory(base.Add(-time.Minute), base.Add(time.Minute), 600)
	require.NoError(t, err)
	require.Len(t, series, 1)
	require.Nil(t, series[0].Points[0].Watts)
	require.InDelta(t, 50.0, *series[0].Points[0].Temp, 1e-9)
}

func TestGPUHistory_EmptyIsEmptySlice(t *testing.T) {
	s := openStore(t)
	series, err := s.GPUHistory(time.Now().Add(-time.Hour), time.Now(), 600)
	require.NoError(t, err)
	require.NotNil(t, series)
	require.Empty(t, series)
}

func TestGPUHistory_RollupWithinMaxPointsKeepsPeak(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	start := now.Add(-30 * 24 * time.Hour)
	for i := 0; i < 1000; i++ {
		w := 30.0
		if i == 500 {
			w = 250
		}
		ts := start.Add(time.Duration(i) * time.Minute)
		require.NoError(t, s.Insert(gpuSnap(ts, card("vm:9101#0", "A", w, 50, 10), card("vm:9101#1", "B", 10, 40, 1))))
	}
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(-24*time.Hour), time.Time{}, time.Time{}))
	require.NoError(t, s.Insert(gpuSnap(now.Add(-time.Hour), card("vm:9101#0", "A", 30, 50, 10))))

	series, err := s.GPUHistory(start, start.Add(1000*time.Minute), 100)
	require.NoError(t, err)
	require.Len(t, series, 2)
	for _, sr := range series {
		require.NotEmpty(t, sr.Points)
		require.LessOrEqual(t, len(sr.Points), 100)
	}
	peak := 0.0
	for _, p := range series[0].Points {
		peak = max(peak, *p.WattsMax)
	}
	require.InDelta(t, 250.0, peak, 1e-9)

	series, err = s.GPUHistory(now.Add(-2*time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, series, 1)
	require.Len(t, series[0].Points, 1)
	require.Equal(t, now.Add(-time.Hour), series[0].Points[0].Time.UTC())
}

func TestPruneTiers_GPUTiers(t *testing.T) {
	s := openStore(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	old := now.Add(-20 * 24 * time.Hour).Add(17 * time.Second)
	mid := now.Add(-10 * 24 * time.Hour).Add(17 * time.Second)
	recent := now.Add(-2 * 24 * time.Hour).Add(17 * time.Second)
	for _, ts := range []time.Time{old, mid, recent} {
		require.NoError(t, s.Insert(gpuSnap(ts, card("vm:9101#0", "A", 30, 50, 10))))
	}
	require.NoError(t, s.Rollup(now))
	require.NoError(t, s.PruneTiers(now.Add(-7*24*time.Hour), now.Add(-15*24*time.Hour), time.Time{}))

	series, err := s.GPUHistory(now.Add(-30*24*time.Hour), now, 600)
	require.NoError(t, err)
	require.Len(t, series, 1)
	require.Len(t, series[0].Points, 2)
	require.Equal(t, mid.Truncate(time.Minute), series[0].Points[0].Time.UTC())

	series, err = s.GPUHistory(recent, now, 600)
	require.NoError(t, err)
	require.Len(t, series[0].Points, 1)
	require.Equal(t, recent, series[0].Points[0].Time.UTC())
	series, err = s.GPUHistory(mid.Add(-time.Minute), mid.Add(time.Minute), 600)
	require.NoError(t, err)
	require.Len(t, series, 1)
	require.Equal(t, mid.Truncate(time.Minute), series[0].Points[0].Time.UTC())
}
