package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

func TestMergeGPUCard(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()
	const from, to = "10.0.0.1:9101#0", "GPU-1"
	base := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	f := func(v float64) *float64 { return &v }
	put := func(at time.Time, key string, w float64, util *float64) {
		require.NoError(t, s.Insert(metrics.Snapshot{Time: at, GPUs: []gpu.GPU{
			{Key: key, Name: "RTX", Source: "vm", Watts: &w, UtilPercent: util},
			{Key: "10.0.0.1:9101#1", Name: "RTX", Source: "vm", Watts: f(1)},
		}}))
	}
	put(base, from, 100, f(10))
	put(base.Add(60*time.Second), from, 100, nil)
	put(base.Add(70*time.Second), from, 100, f(10))
	put(base.Add(80*time.Second), from, 100, f(20))
	put(base.Add(100*time.Second), to, 200, f(60))
	put(base.Add(120*time.Second), to, 50, f(5))
	require.NoError(t, s.Rollup(base.Add(3*time.Minute)))

	energy := []EnergyRow{{Component: "gpu:" + from, Currency: "BYN", Wh: 100, Cost: 3}, {Component: "gpu:" + from, Wh: 7}, {Component: "cpu", Currency: "BYN", Wh: 40, Cost: 1}}
	require.NoError(t, s.AddEnergy(base, energy, true))
	require.NoError(t, s.AddEnergy(base, []EnergyRow{{Component: "gpu:" + to, Currency: "BYN", Wh: 50, Cost: 2}}, true))
	closed := base.Add(time.Hour)
	require.NoError(t, s.CloseMonth("2026-11", energy, closed, true))

	name, ok, err := s.GPUCardName(from)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "RTX", name)

	require.NoError(t, s.MergeGPUCard(from, to))
	require.NoError(t, s.MergeGPUCard(from, to))

	_, ok, err = s.GPUCardName(from)
	require.NoError(t, err)
	require.False(t, ok)
	cards, err := s.GPUCards()
	require.NoError(t, err)
	require.Len(t, cards, 2)

	joined := []EnergyRow{{"cpu", "BYN", 40, 1}, {"gpu:" + to, "", 7, 0}, {"gpu:" + to, "BYN", 150, 5}}
	hour, err := s.EnergyBetween(base, base.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, joined, hour)
	counter, err := s.Counter()
	require.NoError(t, err)
	require.Equal(t, joined, counter.Rows)
	months, err := s.Months()
	require.NoError(t, err)
	require.Len(t, months, 1)
	require.True(t, months[0].Partial)
	require.Equal(t, closed, months[0].ClosedAt)
	require.Equal(t, []EnergyRow{{"cpu", "BYN", 40, 1}, {"gpu:" + to, "", 7, 0}, {"gpu:" + to, "BYN", 100, 3}}, months[0].Rows)

	minute := func() (n int, w, wMax, u, uMax float64, weights string) {
		require.NoError(t, s.db.QueryRow(`SELECT n, watts_avg, watts_max, util_avg, util_max, weights FROM gpu_samples_1m
			WHERE card_key = ? AND ts = ?`, to, base.Add(time.Minute).UnixNano()).Scan(&n, &w, &wMax, &u, &uMax, &weights))
		return
	}
	check := func() {
		n, w, wMax, u, uMax, weights := minute()
		require.Equal(t, 4, n)
		require.InDelta(t, 125, w, 1e-9)
		require.InDelta(t, 200, wMax, 1e-9)
		require.InDelta(t, 30, u, 1e-9)
		require.InDelta(t, 60, uMax, 1e-9)
		require.JSONEq(t, `[4,0,3,17500000000.0]`, weights)
	}
	check()
	_, err = s.db.Exec(`DELETE FROM gpu_samples_1m`)
	require.NoError(t, err)
	require.NoError(t, s.Rollup(base.Add(3*time.Minute)))
	check()

	hist, err := s.GPUHistory(base, base.Add(3*time.Minute), 1000)
	require.NoError(t, err)
	require.Len(t, hist, 2)
	require.Equal(t, to, hist[1].Key)
	require.Len(t, hist[1].Points, 6)
	require.Len(t, hist[0].Points, 6)
}

func TestMergeGPUCard_LegacyMinute(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()
	for _, r := range []struct {
		key     string
		n       int
		w       any
		weights any
	}{{"vm#0", 30, 100.0, nil}, {"GPU-1", 10, 20.0, "[10,0,0,5]"}} {
		_, err := s.db.Exec(`INSERT INTO gpu_samples_1m(ts, card_key, n, watts_avg, watts_max, weights) VALUES(60000000000, ?, ?, ?, ?, ?)`, r.key, r.n, r.w, r.w, r.weights)
		require.NoError(t, err)
	}
	require.NoError(t, s.MergeGPUCard("vm#0", "GPU-1"))
	var n int
	var w, top float64
	var weights, temp any
	require.NoError(t, s.db.QueryRow(`SELECT n, watts_avg, watts_max, weights, temp_avg FROM gpu_samples_1m`).Scan(&n, &w, &top, &weights, &temp))
	require.Equal(t, 40, n)
	require.InDelta(t, 80, w, 1e-9)
	require.InDelta(t, 100, top, 1e-9)
	require.Nil(t, weights)
	require.Nil(t, temp)
}
