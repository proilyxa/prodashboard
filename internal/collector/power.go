package collector

import (
	"log"
	"strings"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

// A physical disk is counted once even when its partitions belong to several arrays (Synology).
func estimateDiskWatts(devs []metrics.PhysDisk, active func(string) bool, e settings.Energy) (float64, bool) {
	var total float64
	counted := false
	seen := map[string]bool{}
	var add func(d metrics.PhysDisk)
	add = func(d metrics.PhysDisk) {
		if d.Kind == "raid" || d.Kind == "zpool" {
			for _, m := range d.Members {
				add(m)
			}
			return
		}
		if seen[d.Name] {
			return
		}
		seen[d.Name] = true
		w := e.DiskSSD
		switch {
		case strings.HasPrefix(d.Name, "nvme") || strings.HasPrefix(d.Device, "/dev/nvme"):
			w = e.DiskNVMe
		case d.Kind == "hdd":
			w = e.DiskHDD
		}
		switch {
		case active(d.Name):
			total += w.Active
		case d.Standby:
			total += w.Standby
		default:
			total += w.Idle
		}
		counted = true
	}
	for _, d := range devs {
		add(d)
	}
	return total, counted
}

func diskActivity(prev, cur map[string]metrics.DiskIO) func(string) bool {
	return func(name string) bool {
		p, ok := prev[name]
		if !ok {
			return false
		}
		c, ok := cur[name]
		if !ok {
			return false
		}
		return c.ReadSectors != p.ReadSectors || c.WriteSectors != p.WriteSectors
	}
}

func buildPowerBreakdown(p *metrics.Power, gpus []gpu.GPU, disks *float64, other float64) *metrics.PowerBreakdown {
	var pb metrics.PowerBreakdown
	addComp := func(c metrics.PowerComponent) {
		pb.Components = append(pb.Components, c)
		pb.TotalWatts += c.Watts
	}
	if p != nil {
		addComp(metrics.PowerComponent{Key: "cpu", Label: "CPU", Watts: p.CPUWatts})
	}
	for _, g := range gpus {
		if g.Watts == nil {
			continue
		}
		label := g.Alias
		if label == "" {
			label = metrics.GPULabel(g.Key, g.Name, g.Source)
		}
		key := g.Key
		if key == "" {
			key = g.Source + "#" + g.Name
		}
		addComp(metrics.PowerComponent{Key: "gpu:" + key, Label: label, Watts: *g.Watts})
	}
	if disks != nil {
		addComp(metrics.PowerComponent{Key: "disks", Label: "Disks", Watts: *disks, Estimated: true})
	}
	if other > 0 {
		addComp(metrics.PowerComponent{Key: "other", Label: "Other", Watts: other, Estimated: true})
	}
	if len(pb.Components) == 0 {
		return nil
	}
	return &pb
}

func (c *Collector) fillPowerBreakdown(snap *metrics.Snapshot) {
	energy := c.settings.Get().Energy
	cur, err := metrics.ReadDiskStats(c.procPath)
	if err != nil {
		cur = nil
	}
	var disks *float64
	if w, ok := estimateDiskWatts(snap.BlockDevices, diskActivity(c.prevDiskIO, cur), energy); ok {
		disks = &w
	}
	c.prevDiskIO = cur
	snap.PowerBreakdown = buildPowerBreakdown(snap.Power, snap.GPUs, disks, energy.OtherWatts)
}

func (c *Collector) fillEnergy(snap *metrics.Snapshot) {
	if c.meter == nil {
		return
	}
	if err := c.meter.Add(snap.Time, snap.PowerBreakdown); err != nil {
		log.Printf("energy: %v", err)
	}
	view, err := c.meter.CounterView()
	if err != nil {
		log.Printf("energy counter: %v", err)
	}
	snap.EnergyCounter = view
}
