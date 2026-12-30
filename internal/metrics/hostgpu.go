package metrics

import (
	"bufio"
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
)

const HostGPUSource = "host"

var hostGPUVendors = map[string]string{
	"i915":   "Intel",
	"xe":     "Intel",
	"amdgpu": "AMD",
}

type HostGPUSampler struct {
	sysPath  string
	hostRoot string
	cards    map[string]*hostCard
	uncore   *counterSample
}

type hostCard struct {
	slot       string
	dir        string
	driver     string
	vendor     string
	name       string
	integrated bool
	perf       *enginePerf
	perfTried  bool
	idle       *counterSample
	energy     *counterSample
}

type counterSample struct {
	v   uint64
	max uint64
	at  time.Time
}

func NewHostGPUSampler(sysPath, hostRoot string) *HostGPUSampler {
	return &HostGPUSampler{sysPath: sysPath, hostRoot: hostRoot, cards: map[string]*hostCard{}}
}

func (s *HostGPUSampler) Sample(now time.Time) []gpu.GPU {
	base := filepath.Join(s.sysPath, "class", "drm")
	entries, _ := os.ReadDir(base)
	seen := map[string]bool{}
	var out []gpu.GPU
	needUncore := false
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || !allDigits(strings.TrimPrefix(name, "card")) {
			continue
		}
		dir := filepath.Join(base, name)
		dev := filepath.Join(dir, "device")
		driver := linkBase(filepath.Join(dev, "driver"))
		vendor, ok := hostGPUVendors[driver]
		if !ok {
			continue
		}
		slot := linkBase(dev)
		if slot == "" {
			continue
		}
		c := s.cards[slot]
		if c == nil || c.driver != driver || c.dir != dir {
			if c != nil {
				c.close()
			}
			c = &hostCard{slot: slot, dir: dir, driver: driver, vendor: vendor,
				integrated: vendor == "Intel" && strings.HasSuffix(slot, ":00:02.0")}
			c.name = cardName(s.hostRoot, dev, vendor, c.integrated)
			s.cards[slot] = c
		}
		seen[slot] = true
		g := gpu.GPU{
			Name:         c.name,
			Vendor:       vendor,
			Source:       HostGPUSource,
			Key:          HostGPUSource + "#" + slot,
			InCPUPackage: c.integrated,
			Integrated:   c.integrated,
			Driver:       driver,
		}
		s.fill(c, &g, now)
		if c.integrated {
			needUncore = true
		}
		out = append(out, g)
	}
	out = append(out, s.samplePCI(seen)...)
	s.drop(seen)
	if needUncore {
		if w := s.uncoreWatts(now); w != nil {
			for i := range out {
				if out[i].InCPUPackage {
					out[i].Watts = w
				}
			}
		}
	} else {
		s.uncore = nil
	}
	return out
}

func (s *HostGPUSampler) samplePCI(seen map[string]bool) []gpu.GPU {
	base := filepath.Join(s.sysPath, "bus", "pci", "devices")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []gpu.GPU
	for _, e := range entries {
		slot := e.Name()
		dev := filepath.Join(base, slot)
		if seen[slot] || !isDisplayClass(dev) {
			continue
		}
		driver := linkBase(filepath.Join(dev, "driver"))
		if passedToVM(driver) || (driver == "" && isSecondaryFunction(base, slot)) {
			continue
		}
		c := s.cards[slot]
		if c == nil || c.driver != driver || c.dir != dev {
			if c != nil {
				c.close()
			}
			vendor := pciVendor(s.hostRoot, dev)
			c = &hostCard{slot: slot, dir: dev, driver: driver, vendor: vendor,
				integrated: vendor == "Intel" && strings.HasSuffix(slot, ":00:02.0")}
			c.name = cardName(s.hostRoot, dev, vendor, c.integrated)
			s.cards[slot] = c
		}
		seen[slot] = true
		g := gpu.GPU{
			Name:       c.name,
			Vendor:     c.vendor,
			Source:     HostGPUSource,
			Key:        HostGPUSource + "#" + slot,
			Integrated: c.integrated,
			Driver:     driver,
		}
		switch driver {
		case "":
			g.Status = gpu.StatusNoDriver
		case NVIDIADriver:
		default:
			g.Status = gpu.StatusLimited
			hw := hwmonDirs(filepath.Join(dev, "hwmon"))
			g.TempCelsius = firstHwmon(hw, "temp", "_input", 1000)
			g.FanRPM = firstHwmon(hw, "fan", "_input", 1)
			if c.vendor == "NVIDIA" {
				g.Watts = firstHwmon(hw, "power", "_input", 1e6)
			}
		}
		out = append(out, g)
	}
	return out
}

const NVIDIADriver = "nvidia"

func ReadHostNVIDIA(ctx context.Context) (map[string]gpu.GPU, bool) {
	out, err := hostCmd(ctx, 8*time.Second, "nvidia-smi", gpu.NvidiaHostArgs...)
	cards := gpu.ParseNvidiaHost(out)
	if err != nil || len(cards) == 0 {
		if out, err = hostCmd(ctx, 8*time.Second, "nvidia-smi", gpu.NvidiaHostArgsBasic...); err != nil {
			return nil, false
		}
		cards = gpu.ParseNvidiaHost(out)
	}
	return cards, len(cards) > 0
}

func isDisplayClass(dev string) bool {
	return strings.HasPrefix(strings.TrimSpace(readString(filepath.Join(dev, "class"))), "0x03")
}

func passedToVM(driver string) bool {
	return strings.Contains(driver, "vfio") || driver == "pci-stub" || strings.Contains(driver, "pciback")
}

// SR-IOV functions and secondary display outputs never have a driver of their own.
func isSecondaryFunction(base, slot string) bool {
	if _, err := os.Lstat(filepath.Join(base, slot, "physfn")); err == nil {
		return true
	}
	i := strings.LastIndex(slot, ".")
	return i > 0 && slot[i:] != ".0" && isDisplayClass(filepath.Join(base, slot[:i]+".0"))
}

func pciVendor(hostRoot, dev string) string {
	vid := strings.TrimPrefix(strings.TrimSpace(readString(filepath.Join(dev, "vendor"))), "0x")
	switch vid {
	case "8086":
		return "Intel"
	case "1002":
		return "AMD"
	case "10de":
		return "NVIDIA"
	}
	if n := lookupPCIName(hostRoot, vid, ""); n != "" {
		return n
	}
	return "PCI " + vid
}

func (s *HostGPUSampler) Close() {
	s.drop(nil)
	s.uncore = nil
}

func (s *HostGPUSampler) drop(seen map[string]bool) {
	for slot, c := range s.cards {
		if !seen[slot] {
			c.close()
			delete(s.cards, slot)
		}
	}
}

func (s *HostGPUSampler) fill(c *hostCard, g *gpu.GPU, now time.Time) {
	dev := filepath.Join(c.dir, "device")
	hw := hwmonDirs(filepath.Join(dev, "hwmon"))
	g.TempCelsius = firstHwmon(hw, "temp", "_input", 1000)
	g.FanRPM = firstHwmon(hw, "fan", "_input", 1)

	if c.vendor == "AMD" {
		// amdgpu watts are skipped: on an APU they cover the whole socket, which RAPL already counts.
		gpu.FillAMD(dev, g)
		return
	}

	if !c.perfTried {
		c.perfTried = true
		p, err := openEnginePerf(s.sysPath, c.slot, c.integrated)
		if err != nil {
			log.Printf("host GPU %s: engine busy via PMU unavailable (%v), load from idle residency", c.slot, err)
		} else {
			c.perf = p
		}
	}
	if c.perf != nil {
		g.UtilPercent, g.ClockMHz = c.perf.sample(now)
	} else {
		g.UtilPercent = c.idleBusy(now)
	}
	if g.ClockMHz == nil {
		// The GPU wakes up for milliseconds, so an instant reading while idle is noise.
		g.ClockMHz = intelClock(c.dir)
		if g.ClockMHz != nil && g.UtilPercent != nil && *g.UtilPercent < 1 {
			zero := 0.0
			g.ClockMHz = &zero
		}
	}
	if g.TempCelsius == nil && c.integrated {
		if t, ok := ReadPMTGraphicsTemp(s.sysPath); ok {
			g.TempCelsius = &t
		} else if t, ok := ReadCPUTemp(s.sysPath); ok {
			g.TempCelsius, g.TempFromCPU = &t, true
		}
	}
	if !c.integrated {
		g.Watts = deltaWatts(&c.energy, firstEnergy(hw), now)
	}
}

func intelClock(dir string) *float64 {
	var paths []string
	for _, pat := range []string{
		"gt/gt*/rps_act_freq_mhz",
		"gt_act_freq_mhz",
		"device/tile*/gt*/freq0/act_freq",
	} {
		m, _ := filepath.Glob(filepath.Join(dir, pat))
		paths = append(paths, m...)
	}
	var best *float64
	for _, p := range paths {
		if v, ok := readUint(p); ok {
			if f := float64(v); best == nil || f > *best {
				best = &f
			}
		}
	}
	return best
}

func (c *hostCard) idleBusy(now time.Time) *float64 {
	for _, rel := range []string{
		"gt/gt0/rc6_residency_ms",
		"power/rc6_residency_ms",
		"device/tile0/gt0/gtidle/idle_residency_ms",
	} {
		v, ok := readUint(filepath.Join(c.dir, rel))
		if !ok {
			continue
		}
		prev := c.idle
		c.idle = &counterSample{v: v, at: now}
		if prev == nil || v < prev.v {
			return nil
		}
		dt := now.Sub(prev.at).Milliseconds()
		if dt <= 0 {
			return nil
		}
		busy := clampPct(100 - float64(v-prev.v)/float64(dt)*100)
		return &busy
	}
	c.idle = nil
	return nil
}

func (c *hostCard) close() {
	if c.perf != nil {
		c.perf.close()
		c.perf = nil
	}
}

func (s *HostGPUSampler) uncoreWatts(now time.Time) *float64 {
	r, ok := ReadRAPLUncore(s.sysPath)
	if !ok {
		s.uncore = nil
		return nil
	}
	return deltaWatts(&s.uncore, &counterSample{v: r.EnergyUj, max: r.MaxRangeUj}, now)
}

func deltaWatts(prev **counterSample, cur *counterSample, now time.Time) *float64 {
	if cur == nil {
		*prev = nil
		return nil
	}
	cur.at = now
	p := *prev
	*prev = cur
	if p == nil {
		return nil
	}
	w, ok := WattsFromDelta(p.v, cur.v, cur.max, now.Sub(p.at))
	if !ok {
		return nil
	}
	return &w
}

func cardName(hostRoot, dev, vendor string, integrated bool) string {
	if vendor == "AMD" {
		if n := gpu.AMDProductName(hostRoot, dev); n != "" {
			return n
		}
	}
	vid := strings.TrimPrefix(strings.TrimSpace(readString(filepath.Join(dev, "vendor"))), "0x")
	did := strings.TrimPrefix(strings.TrimSpace(readString(filepath.Join(dev, "device"))), "0x")
	n := lookupPCIName(hostRoot, vid, did)
	if n == "" {
		n = embeddedPCIName(vid, did)
	}
	if n != "" {
		if i := strings.LastIndex(n, "["); i >= 0 && strings.HasSuffix(n, "]") {
			n = n[i+1 : len(n)-1]
		}
		if !strings.HasPrefix(n, vendor) {
			n = vendor + " " + n
		}
		return n
	}
	if integrated {
		return vendor + " iGPU"
	}
	return vendor + " GPU"
}

var pciIDsPaths = []string{"usr/share/hwdata/pci.ids", "usr/share/misc/pci.ids", "usr/share/pci.ids"}

func lookupPCIName(hostRoot, vendorID, deviceID string) string {
	if vendorID == "" {
		return ""
	}
	vendorID, deviceID = strings.ToLower(vendorID), strings.ToLower(deviceID)
	for _, rel := range pciIDsPaths {
		f, err := os.Open(filepath.Join(hostRoot, rel))
		if err != nil {
			continue
		}
		name := scanPCIIDs(bufio.NewScanner(f), vendorID, deviceID)
		f.Close()
		if name != "" {
			return name
		}
	}
	return ""
}

func scanPCIIDs(sc *bufio.Scanner, vendorID, deviceID string) string {
	inVendor := false
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] != '\t' {
			if inVendor {
				return ""
			}
			inVendor = strings.HasPrefix(line, vendorID+"  ")
			if inVendor && deviceID == "" {
				return strings.TrimSpace(line[len(vendorID):])
			}
			continue
		}
		if inVendor && !strings.HasPrefix(line, "\t\t") && strings.HasPrefix(line, "\t"+deviceID+"  ") {
			return strings.TrimSpace(line[len(deviceID)+3:])
		}
	}
	return ""
}

func hwmonDirs(base string) []string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	dirs := make([]string, 0, len(entries))
	for _, e := range entries {
		dirs = append(dirs, filepath.Join(base, e.Name()))
	}
	return dirs
}

func firstHwmon(dirs []string, prefix, suffix string, div float64) *float64 {
	for _, d := range dirs {
		for n := 1; n <= 8; n++ {
			if v, ok := readUint(filepath.Join(d, prefix+strconv.Itoa(n)+suffix)); ok {
				f := float64(v) / div
				return &f
			}
		}
	}
	return nil
}

func firstEnergy(dirs []string) *counterSample {
	for _, d := range dirs {
		if v, ok := readUint(filepath.Join(d, "energy1_input")); ok {
			return &counterSample{v: v}
		}
	}
	return nil
}

func linkBase(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func readString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readUint(path string) (uint64, bool) {
	s := strings.TrimSpace(readString(path))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	return v, err == nil
}

func clampPct(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	}
	return v
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
