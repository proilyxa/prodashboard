package health

import (
	"fmt"
	"slices"
	"strings"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

const (
	chipWarn, chipCrit   = 85, 95
	hddWarn, hddCrit     = 52, 60
	ssdWarn, ssdCrit     = 65, 75
	nvmeWarn, nvmeCrit   = 75, 85
	spaceWarn, spaceCrit = 90, 95
)

func Evaluate(s metrics.Snapshot, muted []string) *metrics.Health {
	h := &metrics.Health{Checks: []metrics.HealthCheck{}}
	for _, c := range []*metrics.HealthCheck{
		arrays(s.BlockDevices), smart(s.BlockDevices), space(s.Disks), diskTemps(s.BlockDevices),
		cpuTemp(s.Temps), gpus(s.GPUs), agents(s.GPUAgents),
	} {
		if c == nil {
			continue
		}
		c.Status = metrics.HealthOK
		if c.Items == nil {
			c.Items = []metrics.HealthItem{}
		}
		for i := range c.Items {
			it := &c.Items[i]
			if it.Muted = slices.Contains(muted, it.ID); it.Muted {
				continue
			}
			if it.Severity == metrics.HealthCritical {
				h.Critical++
				c.Status = metrics.HealthCritical
			} else {
				h.Warnings++
				if c.Status == metrics.HealthOK {
					c.Status = metrics.HealthWarning
				}
			}
		}
		h.Checks = append(h.Checks, *c)
	}
	return h
}

func arrays(devs []metrics.PhysDisk) *metrics.HealthCheck {
	c := &metrics.HealthCheck{ID: "arrays", Title: "RAID and ZFS"}
	n := 0
	for _, d := range devs {
		if d.Array == nil {
			continue
		}
		n++
		add := func(kind, severity, msg string) {
			c.Items = append(c.Items, metrics.HealthItem{ID: "array:" + d.Name + ":" + kind, Severity: severity,
				Target: d.Name + " · " + d.Model, Message: msg})
		}
		a := d.Array
		progress := ""
		if a.SyncPercent != nil {
			progress = fmt.Sprintf(" %.0f%%", *a.SyncPercent)
		}
		switch {
		case d.Kind == "zpool":
			if a.State != "ONLINE" {
				add(strings.ToLower(a.State), metrics.HealthCritical, "Pool state is "+a.State)
			}
		case a.State == "inactive" || a.State == "broken":
			add(a.State, metrics.HealthCritical, "The array is "+a.State+": its data is not available")
		case a.Missing > 0 && a.SyncAction == "recover":
			add("rebuild", metrics.HealthWarning, fmt.Sprintf("Rebuilding%s: %d of %d disks in sync", progress, a.Disks-a.Missing, a.Disks))
		case a.Missing > 0:
			add(fmt.Sprintf("missing%d", a.Missing), metrics.HealthCritical,
				fmt.Sprintf("Degraded: %d of %d disks missing, redundancy is reduced or lost", a.Missing, a.Disks))
		}
	}
	if n == 0 {
		return nil
	}
	c.Summary = count(n, "array") + " checked"
	return c
}

func physical(devs []metrics.PhysDisk) []metrics.PhysDisk {
	var out []metrics.PhysDisk
	seen := map[string]bool{}
	var add func(d metrics.PhysDisk)
	add = func(d metrics.PhysDisk) {
		if d.Kind == "raid" || d.Kind == "zpool" {
			for _, m := range d.Members {
				add(m)
			}
			return
		}
		if !seen[d.Name] {
			seen[d.Name] = true
			out = append(out, d)
		}
	}
	for _, d := range devs {
		add(d)
	}
	return out
}

func diskTarget(d metrics.PhysDisk) string { return d.Model + " · " + d.Device }

func smart(devs []metrics.PhysDisk) *metrics.HealthCheck {
	c := &metrics.HealthCheck{ID: "smart", Title: "Disk health (SMART)"}
	known, unknown := 0, 0
	for _, d := range physical(devs) {
		if d.SmartOK == nil {
			unknown++
			continue
		}
		known++
		if !*d.SmartOK {
			c.Items = append(c.Items, metrics.HealthItem{ID: "smart:" + d.Name + ":" + d.Model, Severity: metrics.HealthCritical,
				Target: diskTarget(d), Message: "SMART reports a failing disk: back up the data and replace it"})
		}
	}
	if known == 0 {
		return nil
	}
	c.Summary = count(known, "disk") + " checked"
	if unknown > 0 {
		c.Summary += fmt.Sprintf(", %d without SMART data", unknown)
	}
	return c
}

func diskTemps(devs []metrics.PhysDisk) *metrics.HealthCheck {
	c := &metrics.HealthCheck{ID: "disk_temp", Title: "Disk temperature"}
	n, hottest := 0, 0.0
	for _, d := range physical(devs) {
		if d.TempCelsius == nil {
			continue
		}
		n++
		t := *d.TempCelsius
		hottest = max(hottest, t)
		warn, crit := float64(ssdWarn), float64(ssdCrit)
		switch {
		case strings.HasPrefix(d.Name, "nvme"):
			warn, crit = nvmeWarn, nvmeCrit
		case d.Kind == "hdd":
			warn, crit = hddWarn, hddCrit
		}
		if it, bad := level("disk_temp:"+d.Name+":"+d.Model, t, warn, crit); bad {
			it.Target, it.Message = diskTarget(d), fmt.Sprintf("%.0f °C, the limit for this type is %.0f °C", t, warn)
			c.Items = append(c.Items, it)
		}
	}
	if n == 0 {
		return nil
	}
	c.Summary = fmt.Sprintf("Hottest %.0f °C. Limits: HDD %d, SATA SSD %d, NVMe %d °C", hottest, hddWarn, ssdWarn, nvmeWarn)
	return c
}

func space(disks []metrics.Disk) *metrics.HealthCheck {
	if len(disks) == 0 {
		return nil
	}
	c := &metrics.HealthCheck{ID: "space", Title: "Free space",
		Summary: fmt.Sprintf("%s checked, the limit is %d%% used", count(len(disks), "file system"), spaceWarn)}
	for _, d := range disks {
		if it, bad := level("space:"+d.Mount, d.UsedPercent, spaceWarn, spaceCrit); bad {
			it.Target = d.Mount
			if d.Volume != "" && d.Volume != d.Mount {
				it.Target = d.Volume + " · " + d.Mount
			}
			it.Message = fmt.Sprintf("%.0f%% used", d.UsedPercent)
			c.Items = append(c.Items, it)
		}
	}
	return c
}

func cpuTemp(t *metrics.Temps) *metrics.HealthCheck {
	if t == nil {
		return nil
	}
	c := &metrics.HealthCheck{ID: "cpu_temp", Title: "CPU temperature",
		Summary: fmt.Sprintf("%.0f °C, the limit is %d °C", t.CPUCelsius, chipWarn)}
	if it, bad := level("cpu_temp", t.CPUCelsius, chipWarn, chipCrit); bad {
		it.Target, it.Message = "CPU", fmt.Sprintf("%.0f °C: check the cooling", t.CPUCelsius)
		c.Items = append(c.Items, it)
	}
	return c
}

func gpus(cards []gpu.GPU) *metrics.HealthCheck {
	c := &metrics.HealthCheck{ID: "gpu", Title: "Graphics cards"}
	n := 0
	for _, g := range cards {
		if g.Hidden {
			continue
		}
		n++
		name := g.Alias
		if name == "" {
			name = g.Name
		}
		msg := ""
		switch g.Status {
		case gpu.StatusNoDriver:
			msg = "No kernel driver is attached: install the driver to see the metrics"
		case gpu.StatusNoTool:
			msg = "nvidia-smi is missing or does not respond"
		case gpu.StatusLimited:
			if g.Vendor == "NVIDIA" {
				msg = "The " + g.Driver + " driver reports few metrics: install the NVIDIA driver"
			}
		}
		if msg != "" {
			c.Items = append(c.Items, metrics.HealthItem{ID: "gpu:" + g.Key + ":" + g.Status, Severity: metrics.HealthWarning, Target: name, Message: msg})
		}
		if g.TempCelsius != nil && !g.TempFromCPU {
			if it, bad := level("gpu_temp:"+g.Key, *g.TempCelsius, chipWarn, chipCrit); bad {
				it.Target, it.Message = name, fmt.Sprintf("%.0f °C, the limit is %d °C", *g.TempCelsius, chipWarn)
				c.Items = append(c.Items, it)
			}
		}
	}
	if n == 0 {
		return nil
	}
	c.Summary = fmt.Sprintf("%s: driver and temperature, the limit is %d °C", count(n, "card"), chipWarn)
	return c
}

func agents(list []gpu.AgentStatus) *metrics.HealthCheck {
	if len(list) == 0 {
		return nil
	}
	c := &metrics.HealthCheck{ID: "agents", Title: "GPU agents"}
	online := 0
	for _, a := range list {
		switch a.State {
		case gpu.AgentOnline:
			online++
			if a.Outdated {
				c.Items = append(c.Items, outdatedAgent(a))
			}
		case gpu.AgentOffline:
			c.Items = append(c.Items, metrics.HealthItem{ID: "agent:" + a.URL, Severity: metrics.HealthWarning, Target: a.URL,
				Message: "The agent is offline (" + a.Error + "): the VM may be off. Its card is not counted in power and energy"})
		}
	}
	c.Summary = fmt.Sprintf("%d of %d online", online, len(list))
	return c
}

// The ID holds the wanted version, so a mute ends with the next one.
func outdatedAgent(a gpu.AgentStatus) metrics.HealthItem {
	it := metrics.HealthItem{ID: fmt.Sprintf("agent:%s:outdated%d", a.URL, gpu.AgentVersion), Severity: metrics.HealthWarning,
		Target: a.URL, Message: "A new agent version is available", Link: "#settings/gpus", LinkText: "Update it in Settings"}
	if !a.CanUpdate() {
		it.Message, it.LinkText = "The agent is outdated and cannot update itself, install the new version by hand", "Open Settings"
	}
	return it
}

func level(id string, v, warn, crit float64) (metrics.HealthItem, bool) {
	switch {
	case v >= crit:
		return metrics.HealthItem{ID: id + ":critical", Severity: metrics.HealthCritical}, true
	case v >= warn:
		return metrics.HealthItem{ID: id + ":warning", Severity: metrics.HealthWarning}, true
	}
	return metrics.HealthItem{}, false
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
