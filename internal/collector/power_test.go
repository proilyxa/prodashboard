package collector

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

func fptr(v float64) *float64 { return &v }

func energyDefaults() settings.Energy { return settings.Defaults(config.Config{}).Energy }

func TestEstimateDiskWatts_StateTable(t *testing.T) {
	e := energyDefaults()
	cases := []struct {
		name    string
		disk    metrics.PhysDisk
		active  bool
		watts   float64
		counted bool
	}{
		{"hdd active", metrics.PhysDisk{Name: "sda", Kind: "hdd"}, true, 7, true},
		{"hdd idle", metrics.PhysDisk{Name: "sda", Kind: "hdd"}, false, 4.5, true},
		{"hdd standby", metrics.PhysDisk{Name: "sda", Kind: "hdd", Standby: true}, false, 0.8, true},
		{"ssd active", metrics.PhysDisk{Name: "sdb", Kind: "ssd"}, true, 2.5, true},
		{"ssd idle", metrics.PhysDisk{Name: "sdb", Kind: "ssd"}, false, 0.5, true},
		{"ssd standby", metrics.PhysDisk{Name: "sdb", Kind: "ssd", Standby: true}, false, 0.5, true},
		{"nvme active", metrics.PhysDisk{Name: "nvme0n1", Device: "/dev/nvme0n1", Kind: "ssd"}, true, 5, true},
		{"nvme idle", metrics.PhysDisk{Name: "nvme0n1", Device: "/dev/nvme0n1", Kind: "ssd"}, false, 1.5, true},
		{"nvme standby", metrics.PhysDisk{Name: "nvme0n1", Device: "/dev/nvme0n1", Kind: "ssd", Standby: true}, false, 1.5, true},
		{"unknown kind is sata ssd", metrics.PhysDisk{Name: "sdc", Kind: "disk"}, false, 0.5, true},
		{"raid array itself not counted", metrics.PhysDisk{Name: "md0", Kind: "raid"}, true, 0, false},
		{"zpool itself not counted", metrics.PhysDisk{Name: "tank", Kind: "zpool"}, true, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			active := func(string) bool { return tc.active }
			w, ok := estimateDiskWatts([]metrics.PhysDisk{tc.disk}, active, e)
			require.Equal(t, tc.counted, ok)
			require.InDelta(t, tc.watts, w, 1e-9)
		})
	}
}

func TestEstimateDiskWatts_ArrayMembersCounted(t *testing.T) {
	e := energyDefaults()
	devs := []metrics.PhysDisk{
		{Name: "md0", Kind: "raid", Members: []metrics.PhysDisk{
			{Name: "sda", Kind: "hdd"}, {Name: "sdb", Kind: "hdd", Standby: true},
		}},
		{Name: "tank", Kind: "zpool", Members: []metrics.PhysDisk{{Name: "nvme0n1", Device: "/dev/nvme0n1", Kind: "ssd"}}},
		{Name: "sdc", Kind: "ssd"},
	}
	active := func(name string) bool { return name == "sda" || name == "nvme0n1" }
	w, ok := estimateDiskWatts(devs, active, e)
	require.True(t, ok)
	require.InDelta(t, 7+0.8+5+0.5, w, 1e-9)
}

func TestEstimateDiskWatts_UsesSettings(t *testing.T) {
	e := energyDefaults()
	e.DiskHDD = settings.DiskWatts{Active: 10, Idle: 6, Standby: 1}
	w, ok := estimateDiskWatts([]metrics.PhysDisk{{Name: "sda", Kind: "hdd"}}, func(string) bool { return false }, e)
	require.True(t, ok)
	require.InDelta(t, 6.0, w, 1e-9)
}

func TestDiskActive_SectorsDelta(t *testing.T) {
	prev := map[string]metrics.DiskIO{"sda": {ReadSectors: 10, WriteSectors: 20}, "sdb": {ReadSectors: 5}}
	cur := map[string]metrics.DiskIO{"sda": {ReadSectors: 10, WriteSectors: 28}, "sdb": {ReadSectors: 5}, "sdc": {ReadSectors: 99}}
	active := diskActivity(prev, cur)
	require.True(t, active("sda"))
	require.False(t, active("sdb"))
	require.False(t, active("sdc"))
	require.False(t, diskActivity(nil, cur)("sda"))
}

func TestBuildPowerBreakdown_AllComponents(t *testing.T) {
	gpus := []gpu.GPU{
		{Name: "RTX 3060", Source: "vm1:9101", Key: "vm1:9101#0", Watts: fptr(30)},
		{Name: "RTX 3060", Source: "vm1:9101", Key: "vm1:9101#1", Watts: fptr(20)},
		{Name: "Arc", Source: "vm2:9101", Key: "vm2:9101#0"},
	}
	pb := buildPowerBreakdown(&metrics.Power{CPUWatts: 15}, gpus, fptr(9.5), 12)
	require.NotNil(t, pb)
	require.Equal(t, []metrics.PowerComponent{
		{Key: "cpu", Label: "CPU", Watts: 15},
		{Key: "gpu:vm1:9101#0", Label: "RTX 3060 · vm1:9101", Watts: 30},
		{Key: "gpu:vm1:9101#1", Label: "RTX 3060 · vm1:9101", Watts: 20},
		{Key: "disks", Label: "Disks", Watts: 9.5, Estimated: true},
		{Key: "other", Label: "Other", Watts: 12, Estimated: true},
	}, pb.Components)
	require.InDelta(t, 15+30+20+9.5+12, pb.TotalWatts, 1e-9)
}

func TestBuildPowerBreakdown_OnlyAvailable(t *testing.T) {
	pb := buildPowerBreakdown(nil, nil, fptr(4.5), 0)
	require.NotNil(t, pb)
	require.Len(t, pb.Components, 1)
	require.Equal(t, "disks", pb.Components[0].Key)
	require.InDelta(t, 4.5, pb.TotalWatts, 1e-9)

	require.Nil(t, buildPowerBreakdown(nil, nil, nil, 0))
}

func TestTick_SnapshotCarriesPowerBreakdown(t *testing.T) {
	proc := t.TempDir()
	stats := "   8       0 sda 100 0 1000 0 10 0 2000 0 0 0 0 0 0 0 0 0 0\n"
	require.NoError(t, os.WriteFile(filepath.Join(proc, "diskstats"), []byte(stats), 0o644))

	sm := testSettings(t, 1, 1, 10, nil)
	update(t, sm, func(s *settings.Settings) { s.Energy.OtherWatts = 10 })
	c := New("/nonexistent-sys", proc, "/", sm, nil, nil)
	c.gpuCache = []gpu.GPU{{Name: "RTX 3060", Source: "vm1:9101", Key: "vm1:9101#0", Watts: fptr(40)}}
	c.blockCache = []metrics.PhysDisk{{Name: "sda", Device: "/dev/sda", Kind: "hdd"}}

	c.tick(context.Background())
	pb := c.Current().PowerBreakdown
	require.NotNil(t, pb)
	keys := map[string]float64{}
	for _, p := range pb.Components {
		keys[p.Key] = p.Watts
	}
	require.NotContains(t, keys, "cpu")
	require.InDelta(t, 40.0, keys["gpu:vm1:9101#0"], 1e-9)
	require.InDelta(t, 4.5, keys["disks"], 1e-9)
	require.InDelta(t, 10.0, keys["other"], 1e-9)
	require.InDelta(t, 54.5, pb.TotalWatts, 1e-9)

	stats = "   8       0 sda 100 0 1000 0 12 0 2016 0 0 0 0 0 0 0 0 0 0\n"
	require.NoError(t, os.WriteFile(filepath.Join(proc, "diskstats"), []byte(stats), 0o644))
	c.tick(context.Background())
	for _, p := range c.Current().PowerBreakdown.Components {
		if p.Key == "disks" {
			require.InDelta(t, 7.0, p.Watts, 1e-9)
		}
	}
}

func TestExcludeInPackageGPU(t *testing.T) {
	gpus := []gpu.GPU{
		{Name: "iGPU", Watts: fptr(4), InCPUPackage: true},
		{Name: "dGPU", Watts: fptr(100)},
	}
	p := &metrics.Power{CPUWatts: 30}
	excludeInPackageGPU(p, gpus)
	require.InDelta(t, 26, p.CPUWatts, 1e-9)

	pb := buildPowerBreakdown(p, gpus, nil, 0)
	require.InDelta(t, 130, pb.TotalWatts, 1e-9)

	p = &metrics.Power{CPUWatts: 3}
	excludeInPackageGPU(p, gpus)
	require.Zero(t, p.CPUWatts)

	excludeInPackageGPU(nil, gpus)
}

func TestDropSocketWatts(t *testing.T) {
	gpus := dropSocketWatts([]gpu.GPU{
		{Name: "AMD APU", Key: "htpc:9101#0", Watts: fptr(13), TempCelsius: fptr(48), SocketPower: true, Integrated: true},
		{Name: "RTX 3060", Key: "vm1:9101#0", Watts: fptr(40)},
	})
	require.Nil(t, gpus[0].Watts)
	require.NotNil(t, gpus[0].TempCelsius)
	require.NotNil(t, gpus[1].Watts)

	pb := buildPowerBreakdown(&metrics.Power{CPUWatts: 20}, gpus, nil, 0)
	require.InDelta(t, 60, pb.TotalWatts, 1e-9)
}

func TestEstimateDiskWatts_DiskInSeveralArraysCountedOnce(t *testing.T) {
	e := energyDefaults()
	sata1 := metrics.PhysDisk{Name: "sata1", Kind: "ssd"}
	sata2 := metrics.PhysDisk{Name: "sata2", Kind: "ssd"}
	devs := []metrics.PhysDisk{
		{Name: "md0", Kind: "raid", Members: []metrics.PhysDisk{sata1, sata2}},
		{Name: "md1", Kind: "raid", Members: []metrics.PhysDisk{sata1, sata2}},
		{Name: "md2", Kind: "raid", Members: []metrics.PhysDisk{sata2}},
		{Name: "md3", Kind: "raid", Members: []metrics.PhysDisk{sata1}},
	}
	w, ok := estimateDiskWatts(devs, func(string) bool { return false }, e)
	require.True(t, ok)
	require.InDelta(t, 2*e.DiskSSD.Idle, w, 1e-9)
}
