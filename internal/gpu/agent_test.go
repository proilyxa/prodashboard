package gpu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func watts(w float64) []GPU { return []GPU{{Name: "RTX", Vendor: "NVIDIA", Watts: &w}} }

func testSource(collect func(context.Context) ([]GPU, error)) *source {
	s := newSource(10*time.Millisecond, collect, func(last []GPU) []GPU {
		return []GPU{{Name: "RTX", Vendor: "NVIDIA", Status: StatusNoTool}}
	})
	s.maxAge, s.wait, s.limit = 150*time.Millisecond, 40*time.Millisecond, 100*time.Millisecond
	return s
}

func TestSource_StaleReadingExpires(t *testing.T) {
	var broken atomic.Bool
	s := testSource(func(context.Context) ([]GPU, error) {
		if broken.Load() {
			return nil, errors.New("driver is gone")
		}
		return watts(120), nil
	})
	g, ok := s.get()
	require.True(t, ok)
	require.InDelta(t, 120, *g[0].Watts, 1e-9)

	broken.Store(true)
	time.Sleep(20 * time.Millisecond)
	g, ok = s.get()
	require.True(t, ok)
	require.NotNil(t, g[0].Watts)

	time.Sleep(200 * time.Millisecond)
	g, ok = s.get()
	require.True(t, ok)
	require.Len(t, g, 1)
	require.Nil(t, g[0].Watts)
	require.Equal(t, StatusNoTool, g[0].Status)

	broken.Store(false)
	time.Sleep(20 * time.Millisecond)
	g, _ = s.get()
	require.NotNil(t, g[0].Watts)
}

func TestSource_SlowOrHungQueryDoesNotBlock(t *testing.T) {
	var calls atomic.Int32
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	s := testSource(func(context.Context) ([]GPU, error) {
		if calls.Add(1) == 1 {
			return watts(50), nil
		}
		<-hang
		return nil, errors.New("killed")
	})
	_, ok := s.get()
	require.True(t, ok)
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	g, ok := s.get()
	require.True(t, ok)
	require.NotNil(t, g[0].Watts)
	require.Less(t, time.Since(start), 100*time.Millisecond)

	time.Sleep(250 * time.Millisecond)
	g, ok = s.get()
	require.True(t, ok)
	require.Nil(t, g[0].Watts)
	require.EqualValues(t, 2, calls.Load())
}

func TestAgentHandler_NotReadyThenOrderedWithVersion(t *testing.T) {
	release := make(chan struct{})
	nv := testSource(func(context.Context) ([]GPU, error) { <-release; return watts(60), nil })
	nv.limit = 5 * time.Second
	amd := testSource(func(context.Context) ([]GPU, error) { return []GPU{{Name: "Radeon", Vendor: "AMD"}}, nil })
	srv := httptest.NewServer(agentHandler(nv, amd))
	defer srv.Close()

	r := PollAgents(context.Background(), []string{srv.URL}, time.Second)[0]
	require.Equal(t, "starting", r.Err)
	require.Empty(t, r.GPUs)

	close(release)
	require.Eventually(t, func() bool {
		r = PollAgents(context.Background(), []string{srv.URL}, time.Second)[0]
		return r.Err == ""
	}, 2*time.Second, 10*time.Millisecond)
	require.Equal(t, AgentVersion, r.Version)
	require.Equal(t, "RTX", r.GPUs[0].Name)
	require.Equal(t, hostOf(srv.URL)+"#1", r.GPUs[1].Key)

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) }))
	defer old.Close()
	require.Equal(t, 1, PollAgents(context.Background(), []string{old.URL}, time.Second)[0].Version)
}

func TestAgentHandler_NoCardsIsEmptyArray(t *testing.T) {
	rec := httptest.NewRecorder()
	agentHandler(testSource(func(context.Context) ([]GPU, error) { return nil, nil })).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gpu", nil))
	var gs []GPU
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &gs))
	require.Equal(t, "[]\n", rec.Body.String())
}

func fakeSMI(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sh")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nvidia-smi"), []byte("#!/bin/sh\n"+script), 0o755))
	t.Setenv("PATH", dir+":/bin:/usr/bin")
}

func TestNvidiaBackend(t *testing.T) {
	sys := t.TempDir()
	pci := filepath.Join(sys, "bus", "pci", "devices")
	card := func(slot, vendor, driver string) {
		dev := filepath.Join(pci, slot)
		require.NoError(t, os.MkdirAll(dev, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dev, "vendor"), []byte(vendor+"\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dev, "class"), []byte("0x030000\n"), 0o644))
		if driver != "" {
			require.NoError(t, os.Symlink("/sys/bus/pci/drivers/"+driver, filepath.Join(dev, "driver")))
		}
	}
	card("0000:01:00.0", "0x1002", "amdgpu")
	b := &nvidiaBackend{sysRoot: sys}

	fakeSMI(t, "exit 9\n")
	g, err := b.collect(context.Background())
	require.NoError(t, err)
	require.Empty(t, g)

	card("0000:02:00.0", "0x10de", "nvidia")
	card("0000:03:00.0", "0x10de", "")
	card("0000:04:00.0", "0x10de", "vfio-pci")
	_, err = b.collect(context.Background())
	require.Error(t, err)
	stubs := b.fallback([]GPU{{Name: "RTX 5090", UUID: "GPU-1"}, {Name: "RTX 3060"}})
	require.Len(t, stubs, 2)
	require.Equal(t, "RTX 5090", stubs[0].Name)
	require.Equal(t, "GPU-1", stubs[0].UUID)
	require.Equal(t, StatusNoTool, stubs[0].Status)
	require.Equal(t, StatusNoDriver, stubs[1].Status)
	require.False(t, stubs[0].HasMetrics())

	stubs = (&nvidiaBackend{sysRoot: t.TempDir()}).fallback(watts(90))
	require.Equal(t, []GPU{{Name: "RTX", Vendor: "NVIDIA", Status: StatusNoTool}}, stubs)
}

func TestRunNvidiaSMI_ExtraFieldsAndOldDriver(t *testing.T) {
	fakeSMI(t, `echo "NVIDIA GeForce RTX 5090, 21.50, 38, 3, 512, 32607, 0, 2310, 62"`)
	g, err := runNvidiaSMI(context.Background())
	require.NoError(t, err)
	require.InDelta(t, 2310, *g[0].ClockMHz, 1e-9)
	require.InDelta(t, 62, *g[0].MemTempCelsius, 1e-9)

	fakeSMI(t, `case "$*" in *temperature.memory*) echo 'Field "temperature.memory" is not a valid field to query.'; exit 2;; esac
echo "Tesla K80, 60.00, 40, 0, 0, 11441, [N/A]"`)
	g, err = runNvidiaSMI(context.Background())
	require.NoError(t, err)
	require.InDelta(t, 60, *g[0].Watts, 1e-9)
	require.Nil(t, g[0].ClockMHz)
}

func TestCollectDRMSysfs_AMDMemoryAndSensors(t *testing.T) {
	for name, c := range map[string]struct {
		rev         byte
		used, total uint64
	}{
		"APU: carved-out memory and RAM": {2, 1072144384 + 100, 2147483648 + 1000},
		"discrete: VRAM only":            {1, 1072144384, 2147483648},
	} {
		t.Run(name, func(t *testing.T) {
			sys := amdCard(t, c.rev)
			dev := filepath.Join(sys, "class", "drm", "card0", "device")
			for f, v := range map[string]string{
				"mem_info_gtt_used": "100", "mem_info_gtt_total": "1000",
				"hwmon/hwmon0/temp1_label": "edge",
				"hwmon/hwmon0/temp2_label": "junction", "hwmon/hwmon0/temp2_input": "71000",
				"hwmon/hwmon0/temp3_label": "mem", "hwmon/hwmon0/temp3_input": "82000",
				"hwmon/hwmon0/pwm1": "51", "hwmon/hwmon0/pwm1_max": "255",
			} {
				require.NoError(t, os.WriteFile(filepath.Join(dev, f), []byte(v+"\n"), 0o644))
			}
			g := collectDRMSysfs(sys)[0]
			require.Equal(t, c.used, *g.MemUsedBytes)
			require.Equal(t, c.total, *g.MemTotalBytes)
			require.InDelta(t, 48, *g.TempCelsius, 1e-9)
			require.InDelta(t, 71, *g.HotspotCelsius, 1e-9)
			require.InDelta(t, 82, *g.MemTempCelsius, 1e-9)
			require.InDelta(t, 20, *g.FanPercent, 1e-9)
		})
	}
}
