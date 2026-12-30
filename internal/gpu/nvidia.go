package gpu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	nvidiaQuery = "name,power.draw,temperature.gpu,utilization.gpu,memory.used,memory.total,fan.speed"
	nvidiaExtra = ",clocks.gr,temperature.memory"
	nvidiaUUID  = ",uuid"
)

func parseNvidiaCSV(out []byte) []GPU {
	var gpus []GPU
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Split(line, ",")
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		uuid := ""
		if last := len(f) - 1; strings.HasPrefix(f[last], "GPU-") {
			uuid, f = f[last], f[:last]
		}
		if len(f) < 7 {
			continue
		}
		g := GPU{
			Name:          f[0],
			Vendor:        "NVIDIA",
			UUID:          uuid,
			Watts:         parseFloatPtr(f[1]),
			TempCelsius:   parseFloatPtr(f[2]),
			UtilPercent:   parseFloatPtr(f[3]),
			MemUsedBytes:  parseMiBPtr(f[4]),
			MemTotalBytes: parseMiBPtr(f[5]),
			FanPercent:    parseFloatPtr(f[6]),
		}
		if len(f) >= 9 {
			g.ClockMHz = parseFloatPtr(f[7])
			if t := parseFloatPtr(f[8]); t != nil {
				g.MemTempCelsius = sanitizeTemp(*t)
			}
		}
		gpus = append(gpus, g)
	}
	return gpus
}

type nvidiaBackend struct {
	sysRoot    string
	persistent bool
}

func (b *nvidiaBackend) collect(ctx context.Context) ([]GPU, error) {
	if !b.persistent {
		enablePersistence(ctx)
	}
	if g, ok := collectNVIDIANVML(ctx); ok {
		noteBackend("NVML (in-process)")
		b.persistent = true
		return g, nil
	}
	g, err := runNvidiaSMI(ctx)
	if err == nil {
		noteBackend("nvidia-smi (per-poll process)")
		b.persistent = true
		return g, nil
	}
	b.persistent = false
	if cards, known := pciNVIDIA(b.sysRoot); known && len(cards) == 0 {
		return nil, nil
	}
	return nil, err
}

func (b *nvidiaBackend) fallback(last []GPU) []GPU {
	cards, known := pciNVIDIA(b.sysRoot)
	if !known {
		cards = make([]GPU, len(last))
		for i := range cards {
			cards[i] = GPU{Vendor: "NVIDIA", Status: StatusNoTool}
		}
	}
	for i := range cards {
		cards[i].Name = "NVIDIA GPU"
		if len(cards) == len(last) {
			cards[i].Name, cards[i].UUID = last[i].Name, last[i].UUID
		}
	}
	return cards
}

func pciNVIDIA(sysRoot string) (cards []GPU, known bool) {
	base := filepath.Join(sysRoot, "bus", "pci", "devices")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, false
	}
	for _, e := range entries {
		dev := filepath.Join(base, e.Name())
		if strings.TrimSpace(readFileString(filepath.Join(dev, "vendor"))) != "0x10de" ||
			!strings.HasPrefix(readFileString(filepath.Join(dev, "class")), "0x03") {
			continue
		}
		g := GPU{Vendor: "NVIDIA", Status: StatusNoDriver}
		if link, err := os.Readlink(filepath.Join(dev, "driver")); err == nil {
			g.Driver, g.Status = filepath.Base(link), StatusLimited
			if strings.Contains(g.Driver, "vfio") {
				continue
			}
			if g.Driver == "nvidia" {
				g.Status = StatusNoTool
			}
		}
		cards = append(cards, g)
	}
	return cards, true
}

// An old driver rejects the whole query if it does not know one of the extra fields.
func runNvidiaSMI(ctx context.Context) ([]GPU, error) {
	out, err := nvidiaSMI(ctx, "--query-gpu="+nvidiaQuery+nvidiaExtra+nvidiaUUID, "--format=csv,noheader,nounits")
	if err != nil && strings.Contains(string(out), "not a valid field") {
		out, err = nvidiaSMI(ctx, "--query-gpu="+nvidiaQuery+nvidiaUUID, "--format=csv,noheader,nounits")
	}
	if err != nil {
		return nil, fmt.Errorf("nvidia-smi: %w", err)
	}
	gpus := parseNvidiaCSV(out)
	if len(gpus) == 0 {
		return nil, errors.New("nvidia-smi: no cards in the reply")
	}
	return gpus, nil
}

func nvidiaSMI(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nvidia-smi", args...)
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	return cmd.Output()
}

func enablePersistence(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _ = nvidiaSMI(ctx, "-pm", "1")
}

var (
	NvidiaHostArgs      = []string{"--query-gpu=pci.bus_id," + nvidiaQuery + nvidiaExtra + nvidiaUUID, "--format=csv,noheader,nounits"}
	NvidiaHostArgsBasic = []string{"--query-gpu=pci.bus_id," + nvidiaQuery + nvidiaUUID, "--format=csv,noheader,nounits"}
)

func ParseNvidiaHost(out []byte) map[string]GPU {
	cards := map[string]GPU{}
	for _, line := range strings.Split(string(out), "\n") {
		bus, rest, ok := strings.Cut(line, ",")
		if !ok {
			continue
		}
		if g := parseNvidiaCSV([]byte(rest)); len(g) == 1 {
			cards[sysfsSlot(bus)] = g[0]
		}
	}
	return cards
}

func sysfsSlot(bus string) string {
	bus = strings.ToLower(strings.TrimSpace(bus))
	if domain, rest, ok := strings.Cut(bus, ":"); ok && len(domain) == 8 {
		return strings.TrimPrefix(domain, "0000") + ":" + rest
	}
	return bus
}
