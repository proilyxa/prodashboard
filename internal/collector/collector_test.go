package collector

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

func TestNetRates_Delta(t *testing.T) {
	prev := []metrics.NetCounter{{Name: "eth0", RxBytes: 1000, TxBytes: 2000}}
	cur := []metrics.NetCounter{{Name: "eth0", RxBytes: 3000, TxBytes: 2000}}
	rates := netRates(prev, cur, 2*time.Second)
	require.Len(t, rates, 1)
	require.Equal(t, "eth0", rates[0].Name)
	require.InDelta(t, 1000.0, rates[0].RxBytesPerSec, 1e-9)
	require.InDelta(t, 0.0, rates[0].TxBytesPerSec, 1e-9)
}

func TestNetRates_NewInterfaceIgnoredUntilSecondSample(t *testing.T) {
	prev := []metrics.NetCounter{}
	cur := []metrics.NetCounter{{Name: "eth0", RxBytes: 5000}}
	rates := netRates(prev, cur, time.Second)
	require.Empty(t, rates)
}

func TestNetRates_CounterReset(t *testing.T) {
	prev := []metrics.NetCounter{{Name: "eth0", RxBytes: 9000}}
	cur := []metrics.NetCounter{{Name: "eth0", RxBytes: 100}}
	rates := netRates(prev, cur, time.Second)
	require.Len(t, rates, 1)
	require.Equal(t, 0.0, rates[0].RxBytesPerSec)
}

func TestNetRatesAt_UsesActualElapsedNotNominal(t *testing.T) {
	prev := []metrics.NetCounter{{Name: "eth0", RxBytes: 0}}
	cur := []metrics.NetCounter{{Name: "eth0", RxBytes: 10000}}
	prevAt := time.Unix(1000, 0)
	now := prevAt.Add(10 * time.Second)
	rates := netRatesAt(prev, cur, prevAt, now, 2*time.Second)
	require.Len(t, rates, 1)
	require.InDelta(t, 1000.0, rates[0].RxBytesPerSec, 1e-9)
}

func TestNetRatesAt_FirstSampleFallsBackToNominal(t *testing.T) {
	prev := []metrics.NetCounter{{Name: "eth0", RxBytes: 0}}
	cur := []metrics.NetCounter{{Name: "eth0", RxBytes: 4000}}
	rates := netRatesAt(prev, cur, time.Time{}, time.Unix(1000, 0), 2*time.Second)
	require.Len(t, rates, 1)
	require.InDelta(t, 2000.0, rates[0].RxBytesPerSec, 1e-9)
}

func TestSubscribeCores_RefCount(t *testing.T) {
	c := New("/nonexistent-sys", "/nonexistent-proc", "/", testSettings(t, 1, 1, 10, nil), nil, nil)
	require.Equal(t, 0, c.coreSubscriberCount())

	ch1, unsub1 := c.SubscribeCores()
	require.Equal(t, 1, c.coreSubscriberCount())
	ch2, unsub2 := c.SubscribeCores()
	require.Equal(t, 2, c.coreSubscriberCount())
	_ = ch1
	_ = ch2

	unsub1()
	require.Equal(t, 1, c.coreSubscriberCount())
	unsub2()
	require.Equal(t, 0, c.coreSubscriberCount())
}

func TestCorePoller_FirstSliceComesWithoutWaitingForTick(t *testing.T) {
	c := New("/nonexistent-sys", "/nonexistent-proc", "/", testSettings(t, 3600, 1, 10, nil), nil, nil)
	require.Nil(t, c.CoreTypes())
	c.mu.Lock()
	c.current = metrics.Snapshot{CPU: &metrics.CPU{PerCore: []float64{10, 20}}}
	c.mu.Unlock()
	require.Len(t, c.CoreTypes(), 2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.runCorePoller(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	ch, unsub := c.SubscribeCores()
	defer unsub()
	select {
	case cores := <-ch:
		require.Len(t, cores, 2)
		require.Equal(t, 20.0, cores[1].LoadPercent)
	case <-time.After(3 * time.Second):
		t.Fatal("first core snapshot waits for a tick")
	}
}

func TestSubscribeProcesses_RefCount(t *testing.T) {
	c := New("/s", "/p", "/", testSettings(t, 1, 1, 10, nil), nil, nil)
	require.Equal(t, 0, c.procSubscriberCount())

	_, unsub1 := c.SubscribeProcesses()
	require.Equal(t, 1, c.procSubscriberCount())
	_, unsub2 := c.SubscribeProcesses()
	require.Equal(t, 2, c.procSubscriberCount())

	unsub1()
	require.Equal(t, 1, c.procSubscriberCount())
	unsub2()
	require.Equal(t, 0, c.procSubscriberCount())
}

func TestSubscribeProcesses_FreshCacheDeliveredImmediately(t *testing.T) {
	c := New("/s", "/p", "/", testSettings(t, 1, 1, 10, nil), nil, nil)
	c.broadcastProcs([]metrics.Process{{PID: 42}})

	ch, unsub := c.SubscribeProcesses()
	defer unsub()
	select {
	case procs := <-ch:
		require.Len(t, procs, 1)
		require.Equal(t, int32(42), procs[0].PID)
	default:
		t.Fatal("no fresh snapshot on subscribe")
	}
	require.Empty(t, c.procWake)
}

func TestSubscribeProcesses_StaleCacheWakesPoller(t *testing.T) {
	c := New("/s", "/p", "/", testSettings(t, 1, 1, 10, nil), nil, nil)
	c.broadcastProcs([]metrics.Process{{PID: 42}})
	c.procLastAt = time.Now().Add(-time.Minute)

	ch, unsub := c.SubscribeProcesses()
	defer unsub()
	require.Empty(t, ch)
	require.Len(t, c.procWake, 1)
}

func TestProcessPoller_FirstSliceComesWithoutWaitingForTick(t *testing.T) {
	c := New("/nonexistent-sys", "/proc", "/", testSettings(t, 1, 3600, 5, nil), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.runProcessPoller(ctx) }()
	defer func() { cancel(); <-done }()

	ch, unsub := c.SubscribeProcesses()
	defer unsub()
	select {
	case procs := <-ch:
		require.NotEmpty(t, procs)
		require.NotNil(t, c.prevProcCPU)
	case <-time.After(10 * time.Second):
		t.Fatal("no first process snapshot")
	}
}
