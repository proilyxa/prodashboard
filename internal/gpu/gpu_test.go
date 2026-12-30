package gpu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseNvidiaCSV(t *testing.T) {
	out := []byte("NVIDIA GeForce RTX 3080, 120.50, 65, 45, 2048, 10240, 42\n" +
		"NVIDIA GeForce RTX 3090, [N/A], 70, 0, 512, 24576, [N/A]\n")
	gpus := parseNvidiaCSV(out)
	require.Len(t, gpus, 2)

	require.Equal(t, "NVIDIA GeForce RTX 3080", gpus[0].Name)
	require.Equal(t, "NVIDIA", gpus[0].Vendor)
	require.NotNil(t, gpus[0].Watts)
	require.InDelta(t, 120.5, *gpus[0].Watts, 1e-9)
	require.NotNil(t, gpus[0].TempCelsius)
	require.InDelta(t, 65, *gpus[0].TempCelsius, 1e-9)
	require.NotNil(t, gpus[0].MemTotalBytes)
	require.Equal(t, uint64(10240)*1024*1024, *gpus[0].MemTotalBytes)
	require.NotNil(t, gpus[0].FanPercent)
	require.InDelta(t, 42, *gpus[0].FanPercent, 1e-9)

	require.Nil(t, gpus[1].Watts)
	require.NotNil(t, gpus[1].TempCelsius)
	require.Nil(t, gpus[1].FanPercent)
}

func TestParseNvidiaCSV_Empty(t *testing.T) {
	require.Empty(t, parseNvidiaCSV([]byte("\n")))
}

func TestCollectDRMSysfs_AMD(t *testing.T) {
	sys := t.TempDir()
	dev := filepath.Join(sys, "class", "drm", "card0", "device")
	hw := filepath.Join(dev, "hwmon", "hwmon3")
	require.NoError(t, os.MkdirAll(hw, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dev, "vendor"), []byte("0x1002\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(hw, "power1_average"), []byte("45000000\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(hw, "temp1_input"), []byte("61000\n"), 0o644))

	require.NoError(t, os.MkdirAll(filepath.Join(sys, "class", "drm", "card0-DP-1"), 0o755))

	gpus := collectDRMSysfs(sys)
	require.Len(t, gpus, 1)
	require.Equal(t, "AMD", gpus[0].Vendor)
	require.NotNil(t, gpus[0].Watts)
	require.InDelta(t, 45.0, *gpus[0].Watts, 1e-9)
	require.NotNil(t, gpus[0].TempCelsius)
	require.InDelta(t, 61.0, *gpus[0].TempCelsius, 1e-9)
}

func amdCard(t *testing.T, metricsRev byte) string {
	t.Helper()
	sys := t.TempDir()
	dev := filepath.Join(sys, "class", "drm", "card0", "device")
	hw := filepath.Join(dev, "hwmon", "hwmon0")
	require.NoError(t, os.MkdirAll(hw, 0o755))
	write := func(path, v string) { require.NoError(t, os.WriteFile(path, []byte(v), 0o644)) }
	write(filepath.Join(dev, "vendor"), "0x1002\n")
	write(filepath.Join(hw, "power1_average"), "12701000\n")
	write(filepath.Join(hw, "temp1_input"), "48000\n")
	write(filepath.Join(hw, "freq1_input"), "800000000\n")
	write(filepath.Join(dev, "gpu_busy_percent"), "7\n")
	write(filepath.Join(dev, "mem_info_vram_used"), "1072144384\n")
	write(filepath.Join(dev, "mem_info_vram_total"), "2147483648\n")
	if metricsRev > 0 {
		write(filepath.Join(dev, "gpu_metrics"), string([]byte{120, 0, metricsRev, 1, 0, 0}))
	}
	return sys
}

func TestCollectDRMSysfs_AMDAPU(t *testing.T) {
	gpus := collectDRMSysfs(amdCard(t, 2))
	require.Len(t, gpus, 1)
	g := gpus[0]
	require.True(t, g.Integrated)
	require.True(t, g.SocketPower)
	require.InDelta(t, 12.701, *g.Watts, 1e-9)
	require.InDelta(t, 7, *g.UtilPercent, 1e-9)
	require.Equal(t, uint64(1072144384), *g.MemUsedBytes)
	require.Equal(t, uint64(2147483648), *g.MemTotalBytes)
	require.InDelta(t, 800, *g.ClockMHz, 1e-9)
}

func TestCollectDRMSysfs_AMDName(t *testing.T) {
	sys := amdCard(t, 2)
	dev := filepath.Join(sys, "class", "drm", "card0", "device")
	require.NoError(t, os.WriteFile(filepath.Join(dev, "device"), []byte("0x1900\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dev, "revision"), []byte("0xd5\n"), 0o644))

	require.Equal(t, "AMD GPU (card0)", collectDRMSysfs(sys)[0].Name)

	root := t.TempDir()
	ids := filepath.Join(root, "usr", "share", "libdrm", "amdgpu.ids")
	require.NoError(t, os.MkdirAll(filepath.Dir(ids), 0o755))
	require.NoError(t, os.WriteFile(ids, []byte("# List of AMDGPU IDs\n\n1.0.0\n"+
		"1900,\tD4,\tAMD Radeon 780M Graphics\n"+
		"1900,\tD6,\tAMD Radeon 760M Graphics\n"+
		"1900,\tD5,\tAMD Radeon 780M Graphics\n"), 0o644))
	old := agentRoot
	agentRoot = root
	t.Cleanup(func() { agentRoot = old })

	require.Equal(t, "AMD Radeon 780M Graphics", collectDRMSysfs(sys)[0].Name)
}

func TestCollectDRMSysfs_AMDDiscrete(t *testing.T) {
	for name, rev := range map[string]byte{"gpu_metrics v1": 1, "no gpu_metrics": 0} {
		t.Run(name, func(t *testing.T) {
			g := collectDRMSysfs(amdCard(t, rev))[0]
			require.False(t, g.Integrated)
			require.False(t, g.SocketPower)
			require.NotNil(t, g.Watts)
			require.NotNil(t, g.UtilPercent)
		})
	}
}

func TestCollectDRMSysfs_SkipsNvidia(t *testing.T) {
	sys := t.TempDir()
	dev := filepath.Join(sys, "class", "drm", "card0", "device")
	require.NoError(t, os.MkdirAll(dev, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dev, "vendor"), []byte("0x10de\n"), 0o644))
	require.Empty(t, collectDRMSysfs(sys))
}

func TestHostOf(t *testing.T) {
	require.Equal(t, "10.0.0.5:9101", hostOf("http://10.0.0.5:9101"))
	require.Equal(t, "10.0.0.5:9101", hostOf("http://10.0.0.5:9101/"))
}

func TestPoll_KeyPerCardWithinAgent(t *testing.T) {
	two := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"RTX 3060","vendor":"NVIDIA"},{"name":"RTX 3060","vendor":"NVIDIA"}]`))
	}))
	defer two.Close()
	one := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"RTX 3060","vendor":"NVIDIA"}]`))
	}))
	defer one.Close()

	gs := Poll(context.Background(), []string{two.URL, one.URL}, 2*time.Second)
	require.Len(t, gs, 3)
	h2, h1 := hostOf(two.URL), hostOf(one.URL)
	require.Equal(t, h2+"#0", gs[0].Key)
	require.Equal(t, h2+"#1", gs[1].Key)
	require.Equal(t, h1+"#0", gs[2].Key)
}

func TestParseNvidiaCSV_UUID(t *testing.T) {
	const id = "GPU-5c1b3d9e-0000-1111-2222-333344445555"
	full := parseNvidiaCSV([]byte("RTX 5070 Ti, 9.5, 38, 3, 512, 16303, 0, 2310, 62, " + id + "\n"))
	require.Equal(t, id, full[0].UUID)
	require.InDelta(t, 62, *full[0].MemTempCelsius, 1e-9)
	basic := parseNvidiaCSV([]byte("Tesla K80, 60, 40, 0, 0, 11441, [N/A], " + id + "\n"))
	require.Equal(t, id, basic[0].UUID)
	require.Nil(t, basic[0].FanPercent)
	require.Nil(t, basic[0].ClockMHz)
	require.Empty(t, parseNvidiaCSV([]byte("RTX, 9.5, 38, 3, 512, 16303, 0, 2310, 62, [N/A]\n"))[0].UUID)
	require.Equal(t, id, ParseNvidiaHost([]byte("00000000:01:00.0, RTX, 9, 38, 3, 512, 16303, 0, 2310, 62, " + id))["0000:01:00.0"].UUID)
}

func TestAMDUUID(t *testing.T) {
	for file, want := range map[string]string{"3f2a91c05b7d1e44\n": "AMD-3f2a91c05b7d1e44", "0\n": "", "0000000000000000": "", "": ""} {
		dev := t.TempDir()
		if file != "" {
			require.NoError(t, os.WriteFile(filepath.Join(dev, "unique_id"), []byte(file), 0o644))
		}
		var g GPU
		FillAMD(dev, &g)
		require.Equal(t, want, g.UUID)
	}
}

func TestCardID(t *testing.T) {
	require.Equal(t, "GPU-5c1b", GPU{UUID: "GPU-5c1b"}.CardID())
	for _, bad := range []string{"", "vm:9101#0", "<b>", "a b", strings.Repeat("a", 65)} {
		require.Empty(t, GPU{UUID: bad}.CardID(), bad)
	}
}
