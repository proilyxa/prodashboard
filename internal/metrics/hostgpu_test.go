package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
)

func fakeDRMCard(t *testing.T, sys, card, slot, driver, vendor, device string) string {
	t.Helper()
	pci := filepath.Join(sys, "devices", slot)
	require.NoError(t, os.MkdirAll(pci, 0o755))
	drv := filepath.Join(sys, "bus", "pci", "drivers", driver)
	require.NoError(t, os.MkdirAll(drv, 0o755))
	require.NoError(t, os.Symlink(drv, filepath.Join(pci, "driver")))
	writeFile(t, filepath.Join(pci, "vendor"), vendor+"\n")
	writeFile(t, filepath.Join(pci, "device"), device+"\n")
	dir := filepath.Join(sys, "class", "drm", card)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.Symlink(pci, filepath.Join(dir, "device")))
	return dir
}

func TestHostGPUSampler_IntelIGPU(t *testing.T) {
	sys, root := t.TempDir(), t.TempDir()
	card := fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0x3e92")
	writeFile(t, filepath.Join(card, "gt", "gt0", "rc6_residency_ms"), "1000\n")
	writeFile(t, filepath.Join(card, "gt", "gt0", "rps_act_freq_mhz"), "300\n")
	writeFile(t, filepath.Join(card, "gt", "gt1", "rps_act_freq_mhz"), "1400\n")
	require.NoError(t, os.MkdirAll(filepath.Join(sys, "class", "drm", "card0-DP-1"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(sys, "class", "drm", "renderD128"), 0o755))
	uncore := filepath.Join(sys, "class", "powercap", "intel-rapl:0:1")
	writeFile(t, filepath.Join(uncore, "name"), "uncore\n")
	writeFile(t, filepath.Join(uncore, "energy_uj"), "5000000\n")
	writeFile(t, filepath.Join(uncore, "max_energy_range_uj"), "262143328850\n")
	writeFile(t, filepath.Join(root, "usr", "share", "hwdata", "pci.ids"),
		"# comment\n10de  NVIDIA\n\t3e92  wrong vendor\n8086  Intel Corporation\n\t3e91  Other\n\t3e92  CoffeeLake-S GT2 [UHD Graphics 630]\n\t\t1028 0869  subsystem\n")

	s := NewHostGPUSampler(sys, root)
	t0 := time.Unix(1000, 0)
	first := s.Sample(t0)
	require.Len(t, first, 1)
	g := first[0]
	require.Equal(t, "Intel UHD Graphics 630", g.Name)
	require.Equal(t, "Intel", g.Vendor)
	require.Equal(t, "host", g.Source)
	require.Equal(t, "host#0000:00:02.0", g.Key)
	require.True(t, g.InCPUPackage)
	require.True(t, g.Integrated)
	require.Nil(t, g.UtilPercent)
	require.Nil(t, g.Watts)

	writeFile(t, filepath.Join(card, "gt", "gt0", "rc6_residency_ms"), "2500\n")
	writeFile(t, filepath.Join(uncore, "energy_uj"), "11000000\n")
	g = s.Sample(t0.Add(2 * time.Second))[0]
	require.NotNil(t, g.UtilPercent)
	require.InDelta(t, 25, *g.UtilPercent, 1e-9)
	require.NotNil(t, g.Watts)
	require.InDelta(t, 3, *g.Watts, 1e-9)
	require.Nil(t, g.TempCelsius)
	require.False(t, g.TempFromCPU)
	require.Nil(t, g.MemTotalBytes)
	require.NotNil(t, g.ClockMHz)
	require.InDelta(t, 1400, *g.ClockMHz, 1e-9)
}

func fakePCI(t *testing.T, sys, slot, class, driver, vendor, device string) string {
	t.Helper()
	dev := filepath.Join(sys, "bus", "pci", "devices", slot)
	writeFile(t, filepath.Join(dev, "class"), class+"\n")
	writeFile(t, filepath.Join(dev, "vendor"), vendor+"\n")
	writeFile(t, filepath.Join(dev, "device"), device+"\n")
	if driver != "" {
		require.NoError(t, os.Symlink(filepath.Join(sys, "bus", "pci", "drivers", driver), filepath.Join(dev, "driver")))
	}
	return dev
}

func TestHostGPUSampler_CardWithoutDriver(t *testing.T) {
	sys, root := t.TempDir(), t.TempDir()
	fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0xa780")
	fakePCI(t, sys, "0000:00:02.0", "0x030000", "i915", "0x8086", "0xa780")
	fakePCI(t, sys, "0000:01:00.0", "0x030000", "", "0x10de", "0x2b85")
	fakePCI(t, sys, "0000:01:00.1", "0x040300", "", "0x10de", "0x22e8")
	writeFile(t, filepath.Join(root, "usr", "share", "misc", "pci.ids"),
		"10de  NVIDIA Corporation\n\t2b85  GB202 [GeForce RTX 5090]\n")

	gs := NewHostGPUSampler(sys, root).Sample(time.Now())
	require.Len(t, gs, 2)
	require.Empty(t, gs[0].Status)
	require.Equal(t, "i915", gs[0].Driver)
	g := gs[1]
	require.Equal(t, "NVIDIA GeForce RTX 5090", g.Name)
	require.Equal(t, "NVIDIA", g.Vendor)
	require.Equal(t, "host#0000:01:00.0", g.Key)
	require.Equal(t, gpu.StatusNoDriver, g.Status)
	require.False(t, g.Integrated)
	require.False(t, g.HasMetrics())
}

func TestHostGPUSampler_NoDRMAtAll(t *testing.T) {
	sys := t.TempDir()
	fakePCI(t, sys, "0000:00:02.0", "0x030000", "", "0x8086", "0xa780")
	gs := NewHostGPUSampler(sys, t.TempDir()).Sample(time.Now())
	require.Len(t, gs, 1)
	require.Equal(t, gpu.StatusNoDriver, gs[0].Status)
	require.False(t, gs[0].InCPUPackage)
}

func TestHostGPUSampler_SkipsPassedThroughAndSecondaryFunctions(t *testing.T) {
	sys := t.TempDir()
	fakeDRMCard(t, sys, "card0", "0000:01:00.0", "vfio-pci", "0x10de", "0x2684")
	fakePCI(t, sys, "0000:01:00.0", "0x030000", "vfio-pci", "0x10de", "0x2684")
	fakePCI(t, sys, "0000:04:00.0", "0x030000", "vfio-pci", "0x1002", "0x5b60")
	fakePCI(t, sys, "0000:04:00.1", "0x038000", "", "0x1002", "0x5b70")
	vf := fakePCI(t, sys, "0000:05:01.0", "0x030000", "", "0x8086", "0xa780")
	require.NoError(t, os.Symlink("../0000:05:00.0", filepath.Join(vf, "physfn")))
	require.Empty(t, NewHostGPUSampler(sys, t.TempDir()).Sample(time.Now()))
}

func TestHostGPUSampler_DriversWithoutSysfsMetrics(t *testing.T) {
	sys, root := t.TempDir(), t.TempDir()
	fakePCI(t, sys, "0000:01:00.0", "0x030200", "nvidia", "0x10de", "0x2684")
	nv := fakePCI(t, sys, "0000:02:00.0", "0x030000", "nouveau", "0x10de", "0x1c82")
	writeFile(t, filepath.Join(nv, "hwmon", "hwmon2", "temp1_input"), "51000\n")
	fakePCI(t, sys, "0000:03:00.0", "0x030000", "ast", "0x1a03", "0x2000")
	writeFile(t, filepath.Join(root, "usr", "share", "misc", "pci.ids"),
		"1a03  ASPEED Technology, Inc.\n\t2000  ASPEED Graphics Family\n")

	gs := NewHostGPUSampler(sys, root).Sample(time.Now())
	require.Len(t, gs, 3)
	require.Equal(t, NVIDIADriver, gs[0].Driver)
	require.Empty(t, gs[0].Status)
	require.Equal(t, gpu.StatusLimited, gs[1].Status)
	require.InDelta(t, 51, *gs[1].TempCelsius, 1e-9)
	require.Equal(t, gpu.StatusLimited, gs[2].Status)
	require.Equal(t, "ASPEED Technology, Inc.", gs[2].Vendor)
}

func TestHostGPUSampler_DriverAttachedLater(t *testing.T) {
	sys := t.TempDir()
	dev := fakePCI(t, sys, "0000:01:00.0", "0x030000", "", "0x10de", "0x2b85")
	s := NewHostGPUSampler(sys, t.TempDir())
	before := s.Sample(time.Now())[0]
	require.NoError(t, os.Symlink("../../drivers/nvidia", filepath.Join(dev, "driver")))
	after := s.Sample(time.Now())[0]
	require.Equal(t, gpu.StatusNoDriver, before.Status)
	require.Empty(t, after.Status)
	require.Equal(t, before.Key, after.Key)
}

func TestHostGPUSampler_AMD(t *testing.T) {
	sys := t.TempDir()
	card := fakeDRMCard(t, sys, "card1", "0000:05:00.0", "amdgpu", "0x1002", "0x1638")
	dev := filepath.Join(card, "device")
	writeFile(t, filepath.Join(dev, "gpu_busy_percent"), "42\n")
	writeFile(t, filepath.Join(dev, "mem_info_vram_used"), "268435456\n")
	writeFile(t, filepath.Join(dev, "mem_info_vram_total"), "536870912\n")
	writeFile(t, filepath.Join(dev, "hwmon", "hwmon3", "temp1_input"), "47000\n")
	writeFile(t, filepath.Join(dev, "hwmon", "hwmon3", "power1_average"), "15000000\n")

	gs := NewHostGPUSampler(sys, t.TempDir()).Sample(time.Now())
	require.Len(t, gs, 1)
	g := gs[0]
	require.Equal(t, "AMD GPU", g.Name)
	require.False(t, g.InCPUPackage)
	require.False(t, g.Integrated)
	require.InDelta(t, 42, *g.UtilPercent, 1e-9)
	require.Equal(t, uint64(268435456), *g.MemUsedBytes)
	require.Equal(t, uint64(536870912), *g.MemTotalBytes)
	require.InDelta(t, 47, *g.TempCelsius, 1e-9)
	require.Nil(t, g.Watts)
}

func TestHostGPUSampler_CardGoneToVM(t *testing.T) {
	sys := t.TempDir()
	card := fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0x3e92")
	s := NewHostGPUSampler(sys, t.TempDir())
	require.Len(t, s.Sample(time.Now()), 1)
	require.NoError(t, os.RemoveAll(card))
	require.Empty(t, s.Sample(time.Now()))
	require.Empty(t, s.cards)
}

func TestHostGPUSampler_IGPUTempFromCPUPackage(t *testing.T) {
	sys := t.TempDir()
	fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0x7d67")
	writeFile(t, filepath.Join(sys, "class", "hwmon", "hwmon5", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sys, "class", "hwmon", "hwmon5", "temp1_input"), "41000\n")

	g := NewHostGPUSampler(sys, t.TempDir()).Sample(time.Now())[0]
	require.True(t, g.TempFromCPU)
	require.InDelta(t, 41, *g.TempCelsius, 1e-9)
}

func TestHostGPUSampler_IGPUTempFromPMT(t *testing.T) {
	sys := t.TempDir()
	fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0x7d67")
	writeFile(t, filepath.Join(sys, "class", "hwmon", "hwmon5", "name"), "coretemp\n")
	writeFile(t, filepath.Join(sys, "class", "hwmon", "hwmon5", "temp1_input"), "41000\n")
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem5", "guid"), "0x8478657\n")
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem5", "telem"), string(make([]byte, 256)))
	telem := make([]byte, 3352)
	telem[20*8], telem[20*8+1] = 35, 36
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem1", "guid"), "0x1306a0b4\n")
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem1", "telem"), string(telem))

	g := NewHostGPUSampler(sys, t.TempDir()).Sample(time.Now())[0]
	require.False(t, g.TempFromCPU)
	require.InDelta(t, 36, *g.TempCelsius, 1e-9)
}

func TestReadPMTGraphicsTemp_EmptyField(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem1", "guid"), "0x1306a0b4\n")
	writeFile(t, filepath.Join(sys, "class", "intel_pmt", "telem1", "telem"), string(make([]byte, 3352)))
	_, ok := ReadPMTGraphicsTemp(sys)
	require.False(t, ok)
}

func TestHostGPUSampler_IdleClockWithoutPMU(t *testing.T) {
	sys := t.TempDir()
	card := fakeDRMCard(t, sys, "card0", "0000:00:02.0", "i915", "0x8086", "0x7d67")
	writeFile(t, filepath.Join(card, "gt", "gt0", "rc6_residency_ms"), "1000\n")
	writeFile(t, filepath.Join(card, "gt", "gt0", "rps_act_freq_mhz"), "550\n")
	s := NewHostGPUSampler(sys, t.TempDir())
	t0 := time.Unix(1000, 0)
	s.Sample(t0)
	writeFile(t, filepath.Join(card, "gt", "gt0", "rc6_residency_ms"), "3000\n")
	g := s.Sample(t0.Add(2 * time.Second))[0]
	require.InDelta(t, 0, *g.UtilPercent, 1e-9)
	require.Zero(t, *g.ClockMHz)
}
