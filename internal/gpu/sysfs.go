package gpu

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var pciVendorNames = map[string]string{
	"0x1002": "AMD",
	"0x8086": "Intel",
	"0x10de": "NVIDIA",
}

func collectDRMSysfs(sysRoot string) []GPU {
	base := filepath.Join(sysRoot, "class", "drm")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var gpus []GPU
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || !isAllDigits(strings.TrimPrefix(name, "card")) {
			continue
		}
		dev := filepath.Join(base, name, "device")
		vendorID := strings.TrimSpace(readFileString(filepath.Join(dev, "vendor")))
		vendor := pciVendorNames[vendorID]
		if vendor == "" || vendor == "NVIDIA" {
			continue
		}
		g := GPU{Name: vendor + " GPU (" + name + ")", Vendor: vendor}
		if vendor == "AMD" {
			if n := AMDProductName(agentRoot, dev); n != "" {
				g.Name = n
			}
		}
		fillFromHwmon(filepath.Join(dev, "hwmon"), &g)
		if vendor == "AMD" {
			FillAMD(dev, &g)
			if g.Integrated {
				g.SocketPower = g.Watts != nil
			}
		}
		gpus = append(gpus, g)
	}
	return gpus
}

func fillFromHwmon(hwmonBase string, g *GPU) {
	hws, err := os.ReadDir(hwmonBase)
	if err != nil {
		return
	}
	for _, hw := range hws {
		d := filepath.Join(hwmonBase, hw.Name())
		for _, f := range []string{"power1_average", "power1_input"} {
			if v, ok := readMicro(filepath.Join(d, f)); ok {
				w := v / 1e6
				g.Watts = &w
				break
			}
		}
		if v, ok := readMicro(filepath.Join(d, "temp1_input")); ok {
			c := v / 1000.0
			g.TempCelsius = &c
		}
		if v, ok := readMicro(filepath.Join(d, "fan1_input")); ok {
			g.FanRPM = &v
		}
		if v, ok := readMicro(filepath.Join(d, "freq1_input")); ok {
			mhz := v / 1e6
			g.ClockMHz = &mhz
		}
	}
}

func FillAMD(dev string, g *GPU) {
	g.Integrated = isAMDAPU(dev)
	g.UUID = amdUUID(dev)
	if v, ok := readMicro(filepath.Join(dev, "gpu_busy_percent")); ok {
		g.UtilPercent = &v
	}
	used, okU := readMicro(filepath.Join(dev, "mem_info_vram_used"))
	total, okT := readMicro(filepath.Join(dev, "mem_info_vram_total"))
	if okU && okT && total > 0 {
		if g.Integrated {
			// An APU's carved-out VRAM is only part of its memory: the driver also uses system RAM (GTT).
			gttUsed, ok1 := readMicro(filepath.Join(dev, "mem_info_gtt_used"))
			gttTotal, ok2 := readMicro(filepath.Join(dev, "mem_info_gtt_total"))
			if ok1 && ok2 {
				used, total = used+gttUsed, total+gttTotal
			}
		}
		u, t := uint64(used), uint64(total)
		g.MemUsedBytes, g.MemTotalBytes = &u, &t
	}
	hws, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*"))
	for _, hw := range hws {
		labels, _ := filepath.Glob(filepath.Join(hw, "temp*_label"))
		for _, l := range labels {
			v, ok := readMicro(strings.TrimSuffix(l, "_label") + "_input")
			if !ok {
				continue
			}
			switch strings.TrimSpace(readFileString(l)) {
			case "mem":
				g.MemTempCelsius = sanitizeTemp(v / 1000)
			case "junction":
				g.HotspotCelsius = sanitizeTemp(v / 1000)
			}
		}
		if pwm, ok := readMicro(filepath.Join(hw, "pwm1")); ok {
			top, ok := readMicro(filepath.Join(hw, "pwm1_max"))
			if !ok || top <= 0 {
				top = 255
			}
			p := min(pwm/top*100, 100)
			g.FanPercent = &p
		}
	}
}

func amdUUID(dev string) string {
	id := strings.TrimPrefix(strings.TrimSpace(readFileString(filepath.Join(dev, "unique_id"))), "0x")
	if strings.Trim(id, "0") == "" {
		return ""
	}
	return "AMD-" + id
}

// gpu_metrics v2 and v3 are APU formats, v1 is used by discrete cards.
func isAMDAPU(dev string) bool {
	f, err := os.Open(filepath.Join(dev, "gpu_metrics"))
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return hdr[2] >= 2
}

func readMicro(path string) (float64, bool) {
	s := strings.TrimSpace(readFileString(path))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readFileString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}
