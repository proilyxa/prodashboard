package collector

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type memPersister struct{ data []byte }

func (p *memPersister) LoadSettings() ([]byte, bool, error) { return p.data, p.data != nil, nil }
func (p *memPersister) SaveSettings(d []byte) error         { p.data = d; return nil }

func testSettings(t *testing.T, sampleSec, procSec, procCount int, agents []string) *settings.Manager {
	t.Helper()
	d := settings.Defaults(config.Config{})
	d.SampleIntervalSec = sampleSec
	d.ProcessIntervalSec = float64(procSec)
	d.ProcessCount = procCount
	d.GPUAgents = agents
	m, err := settings.NewManager(&memPersister{}, d)
	require.NoError(t, err)
	return m
}

func update(t *testing.T, m *settings.Manager, mod func(s *settings.Settings)) {
	t.Helper()
	s := m.Get()
	mod(&s)
	errs, err := m.Update(s)
	require.NoError(t, err)
	require.Empty(t, errs)
}

func TestGPUAgentsAppliedWithoutRestart(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Test GPU","vendor":"NVIDIA"}]`))
	}))
	defer agent.Close()

	sm := testSettings(t, 1, 1, 10, nil)
	c := New("/nonexistent-sys", "/nonexistent-proc", "/", sm, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.runGPUPoller(ctx) }()
	defer func() { cancel(); <-done }()

	update(t, sm, func(s *settings.Settings) { s.GPUAgents = []string{agent.URL} })
	require.Eventually(t, func() bool { return len(c.currentGPUs()) == 1 }, 5*time.Second, 50*time.Millisecond)

	update(t, sm, func(s *settings.Settings) { s.GPUAgents = nil })
	require.Eventually(t, func() bool { return len(c.currentGPUs()) == 0 }, 5*time.Second, 50*time.Millisecond)
}

func TestProcessCountAppliedWithoutRestart(t *testing.T) {
	sm := testSettings(t, 1, 1, 6, nil)
	c := New("/nonexistent-sys", fakeProcRoot(t, 10), "/", sm, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.runProcessPoller(ctx) }()
	defer func() { cancel(); <-done }()

	ch, unsub := c.SubscribeProcesses()
	defer unsub()
	select {
	case procs := <-ch:
		require.Greater(t, countTop(procs, "cpu"), 2)
	case <-time.After(10 * time.Second):
		t.Fatal("no first process snapshot")
	}

	update(t, sm, func(s *settings.Settings) { s.ProcessCount = 2 })
	deadline := time.After(10 * time.Second)
	for {
		select {
		case procs := <-ch:
			if countTop(procs, "cpu") <= 2 {
				return
			}
		case <-deadline:
			t.Fatal("new process count not applied")
		}
	}
}

type countingStore struct{ n atomic.Int64 }

func (s *countingStore) Insert(metrics.Snapshot) error { s.n.Add(1); return nil }

func TestSampleIntervalAppliedWithoutRestart(t *testing.T) {
	sm := testSettings(t, 1, 1, 10, nil)
	st := &countingStore{}
	c := New("/nonexistent-sys", "/nonexistent-proc", "/", sm, st, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	defer func() { cancel(); <-done }()

	require.Eventually(t, func() bool { return st.n.Load() >= 2 }, 10*time.Second, 20*time.Millisecond)
	update(t, sm, func(s *settings.Settings) { s.SampleIntervalSec = 60 })
	after := st.n.Load()
	time.Sleep(3500 * time.Millisecond)
	require.LessOrEqual(t, st.n.Load()-after, int64(1))
}

func fakeProcRoot(t *testing.T, n int) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		return "/proc"
	}
	root := t.TempDir()
	rest := strings.Repeat(" 0", 36)
	for pid := 1; pid <= n; pid++ {
		dir := filepath.Join(root, strconv.Itoa(pid))
		require.NoError(t, os.Mkdir(dir, 0o755))
		stat := fmt.Sprintf("%d (p%d) S%s\n", pid, pid, rest)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644))
	}
	return root
}

func countTop(procs []metrics.Process, key string) int {
	n := 0
	for _, p := range procs {
		for _, k := range p.Top {
			if k == key {
				n++
			}
		}
	}
	return n
}

func TestHostGPUToggleAppliedWithoutRestart(t *testing.T) {
	sys := t.TempDir()
	pci := filepath.Join(sys, "devices", "0000:00:02.0")
	drv := filepath.Join(sys, "bus", "pci", "drivers", "i915")
	card := filepath.Join(sys, "class", "drm", "card0")
	for _, d := range []string{pci, drv, card} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	require.NoError(t, os.Symlink(drv, filepath.Join(pci, "driver")))
	require.NoError(t, os.Symlink(pci, filepath.Join(card, "device")))

	sm := testSettings(t, 1, 1, 10, nil)
	c := New(sys, "/nonexistent-proc", "/", sm, nil, nil)
	require.Len(t, c.collectGPUs(0), 1)
	require.True(t, c.hasHostGPU.Load())

	update(t, sm, func(s *settings.Settings) { s.HostGPU = false })
	require.Empty(t, c.collectGPUs(0))
	require.False(t, c.hasHostGPU.Load())

	update(t, sm, func(s *settings.Settings) { s.HostGPU = true })
	require.Len(t, c.collectGPUs(0), 1)
}
