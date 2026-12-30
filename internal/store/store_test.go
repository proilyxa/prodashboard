package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/store"
)

func newSnap(ts time.Time, cpu, watts float64) metrics.Snapshot {
	return metrics.Snapshot{
		Time:  ts,
		CPU:   &metrics.CPU{UsagePercent: cpu},
		Power: &metrics.Power{CPUWatts: watts},
		Mem:   &metrics.Mem{TotalBytes: 100, UsedBytes: 50, UsedPercent: 50},
	}
}

func TestInsertAndHistory(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(newSnap(base, 10, 5)))
	require.NoError(t, s.Insert(newSnap(base.Add(time.Minute), 20, 6)))

	points, err := s.History(base.Add(-time.Hour), base.Add(time.Hour), 100)
	require.NoError(t, err)
	require.Len(t, points, 2)
	require.InDelta(t, 10.0, points[0].CPUPercent, 1e-9)
	require.NotNil(t, points[1].CPUWatts)
	require.InDelta(t, 6.0, *points[1].CPUWatts, 1e-9)
}

func TestInsert_NilDeltaMetricsStoredAsNull(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(metrics.Snapshot{
		Time: base,
		CPU:  &metrics.CPU{UsagePercent: 12},
		Mem:  &metrics.Mem{UsedPercent: 40},
	}))

	points, err := s.History(base.Add(-time.Hour), base.Add(time.Hour), 100)
	require.NoError(t, err)
	require.Len(t, points, 1)
	require.InDelta(t, 12.0, points[0].CPUPercent, 1e-9)
	require.Nil(t, points[0].CPUWatts)
	require.Nil(t, points[0].NetRx)
	require.Nil(t, points[0].NetTx)
}

func TestInsert_NoPhysicalIfaceSumsAllInterfaces(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(metrics.Snapshot{Time: base, Net: []metrics.NetIface{
		{Name: "en0", RxBytesPerSec: 100, TxBytesPerSec: 10},
		{Name: "lo0", RxBytesPerSec: 5, TxBytesPerSec: 5},
	}}))
	require.NoError(t, s.Insert(metrics.Snapshot{Time: base.Add(time.Minute), Net: []metrics.NetIface{
		{Name: "eth0", RxBytesPerSec: 300, TxBytesPerSec: 30, Physical: true},
		{Name: "br0", RxBytesPerSec: 300, TxBytesPerSec: 30},
	}}))

	points, err := s.History(base.Add(-time.Hour), base.Add(time.Hour), 100)
	require.NoError(t, err)
	require.Len(t, points, 2)
	require.NotNil(t, points[0].NetRx)
	require.InDelta(t, 105, *points[0].NetRx, 1e-9)
	require.InDelta(t, 15, *points[0].NetTx, 1e-9)
	require.InDelta(t, 300, *points[1].NetRx, 1e-9)
	require.InDelta(t, 30, *points[1].NetTx, 1e-9)
}

func TestHistory_RangeFilter(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(newSnap(base, 10, 5)))
	require.NoError(t, s.Insert(newSnap(base.Add(time.Hour), 20, 6)))

	points, err := s.History(base.Add(-time.Minute), base.Add(time.Minute), 100)
	require.NoError(t, err)
	require.Len(t, points, 1)
}

func TestPrune(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	now := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.Insert(newSnap(now.Add(-48*time.Hour), 1, 1)))
	require.NoError(t, s.Insert(newSnap(now, 2, 2)))

	deleted, err := s.Prune(now.Add(-24 * time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)

	points, err := s.History(now.Add(-72*time.Hour), now.Add(time.Hour), 100)
	require.NoError(t, err)
	require.Len(t, points, 1)
}

func insertAt(t *testing.T, s *store.Store, ts time.Time, cpu float64, watts *float64) {
	t.Helper()
	snap := metrics.Snapshot{Time: ts, CPU: &metrics.CPU{UsagePercent: cpu}}
	if watts != nil {
		snap.Power = &metrics.Power{CPUWatts: *watts}
	}
	require.NoError(t, s.Insert(snap))
}

func TestHistory_AggregatesBucketsAvgAndMax(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()
	ptr := func(f float64) *float64 { return &f }

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	insertAt(t, s, base, 0, ptr(10))
	insertAt(t, s, base.Add(2*time.Second), 100, ptr(30))
	insertAt(t, s, base.Add(4*time.Second), 20, nil)
	insertAt(t, s, base.Add(6*time.Second), 40, ptr(60))

	points, err := s.History(base, base.Add(8*time.Second), 2)
	require.NoError(t, err)
	require.Len(t, points, 2)

	require.InDelta(t, 50, points[0].CPUPercent, 1e-9)
	require.InDelta(t, 100, points[0].CPUPercentMax, 1e-9)
	require.InDelta(t, 20, *points[0].CPUWatts, 1e-9)
	require.InDelta(t, 30, *points[0].CPUWattsMax, 1e-9)
	require.WithinDuration(t, base.Add(time.Second), points[0].Time, time.Microsecond)

	require.InDelta(t, 30, points[1].CPUPercent, 1e-9)
	require.InDelta(t, 40, points[1].CPUPercentMax, 1e-9)
	require.InDelta(t, 60, *points[1].CPUWatts, 1e-9)
	require.InDelta(t, 60, *points[1].CPUWattsMax, 1e-9)
	require.WithinDuration(t, base.Add(5*time.Second), points[1].Time, time.Microsecond)
}

func TestHistory_AllNilBucketStaysNil(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	insertAt(t, s, base, 1, nil)
	insertAt(t, s, base.Add(time.Second), 3, nil)

	points, err := s.History(base, base.Add(2*time.Second), 1)
	require.NoError(t, err)
	require.Len(t, points, 1)
	require.InDelta(t, 2, points[0].CPUPercent, 1e-9)
	require.Nil(t, points[0].CPUWatts)
	require.Nil(t, points[0].CPUWattsMax)
}

func TestHistory_SparseDataKeepsRawPointsWithSelfMax(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()
	w := 12.0

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	insertAt(t, s, base, 1, &w)
	insertAt(t, s, base.Add(time.Minute), 2, nil)

	points, err := s.History(base.Add(-time.Hour), base.Add(time.Hour), 600)
	require.NoError(t, err)
	require.Len(t, points, 2)
	require.InDelta(t, 1, points[0].CPUPercentMax, 1e-9)
	require.InDelta(t, w, *points[0].CPUWattsMax, 1e-9)
	require.InDelta(t, 2, points[1].CPUPercentMax, 1e-9)
	require.Nil(t, points[1].CPUWattsMax)
}

func TestHistory_GapIsNotBridged(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		insertAt(t, s, base.Add(time.Duration(i)*10*time.Second), 10, nil)
		insertAt(t, s, base.Add(61*time.Minute+time.Duration(i)*10*time.Second), 90, nil)
	}
	points, err := s.History(base, base.Add(70*time.Minute), 7)
	require.NoError(t, err)
	require.Len(t, points, 2)
	require.InDelta(t, 10, points[0].CPUPercent, 1e-9)
	require.InDelta(t, 90, points[1].CPUPercent, 1e-9)
	require.True(t, points[0].Time.Before(base.Add(2*time.Minute)))
	require.True(t, points[1].Time.After(base.Add(60*time.Minute)))
}

func TestHistory_EndBoundaryFoldsIntoLastBucket(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()

	base := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	for i := range 11 {
		insertAt(t, s, base.Add(time.Duration(i)*time.Second), float64(i), nil)
	}
	points, err := s.History(base, base.Add(10*time.Second), 5)
	require.NoError(t, err)
	require.Len(t, points, 5)
}
