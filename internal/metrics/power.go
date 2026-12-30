package metrics

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type RAPLReading struct {
	EnergyUj   uint64
	MaxRangeUj uint64
}

func ParseEnergyUj(s string) (uint64, error) {
	return strconv.ParseUint(strings.TrimSpace(s), 10, 64)
}

const maxDomainWatts = 3000

// A counter never makes half a turn between readings, so a larger delta is a reset, not a wraparound.
func WattsFromDelta(prevUj, curUj, maxRangeUj uint64, elapsed time.Duration) (watts float64, ok bool) {
	if elapsed <= 0 {
		return 0, false
	}
	var deltaUj uint64
	if curUj >= prevUj {
		deltaUj = curUj - prevUj
	} else if maxRangeUj >= prevUj {
		deltaUj = (maxRangeUj - prevUj) + curUj
		if deltaUj > maxRangeUj/2 {
			return 0, false
		}
	} else {
		return 0, false
	}
	watts = float64(deltaUj) / 1e6 / elapsed.Seconds()
	return watts, watts <= maxDomainWatts
}

func ReadRAPL(sysRoot string) (RAPLReading, bool) {
	if r, ok := readRAPLPowercap(sysRoot); ok {
		return r, true
	}
	return readRAPLMSR(msrDevice)
}

func readRAPLPowercap(sysRoot string) (RAPLReading, bool) {
	base := filepath.Join(sysRoot, "class", "powercap")
	entries, err := os.ReadDir(base)
	if err != nil {
		return RAPLReading{}, false
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "intel-rapl:") || strings.Count(name, ":") != 1 {
			continue
		}
		dir := filepath.Join(base, name)
		energyRaw, err := os.ReadFile(filepath.Join(dir, "energy_uj"))
		if err != nil {
			continue
		}
		energy, err := ParseEnergyUj(string(energyRaw))
		if err != nil {
			continue
		}
		var maxRange uint64
		if maxRaw, err := os.ReadFile(filepath.Join(dir, "max_energy_range_uj")); err == nil {
			maxRange, _ = ParseEnergyUj(string(maxRaw))
		}
		return RAPLReading{EnergyUj: energy, MaxRangeUj: maxRange}, true
	}
	return RAPLReading{}, false
}

var msrDevice = "/dev/cpu/0/msr"

var raplMSRs = []struct{ unit, energy int64 }{
	{0x606, 0x611},
	{0xC0010299, 0xC001029B},
}

func readRAPLMSR(dev string) (RAPLReading, bool) {
	f, err := os.Open(dev)
	if err != nil {
		return RAPLReading{}, false
	}
	defer f.Close()
	for _, r := range raplMSRs {
		unit, err := readMSR(f, r.unit)
		if err != nil {
			continue
		}
		esu := (unit >> 8) & 0x1f
		if esu == 0 {
			continue
		}
		raw, err := readMSR(f, r.energy)
		if err != nil {
			continue
		}
		unitUj := 1e6 / math.Exp2(float64(esu))
		return RAPLReading{
			EnergyUj:   uint64(float64(raw&0xffffffff) * unitUj),
			MaxRangeUj: uint64(math.Exp2(32) * unitUj),
		}, true
	}
	return RAPLReading{}, false
}

func ReadRAPLUncore(sysRoot string) (RAPLReading, bool) {
	base := filepath.Join(sysRoot, "class", "powercap")
	if entries, err := os.ReadDir(base); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, "intel-rapl:") || strings.Count(name, ":") != 2 {
				continue
			}
			dir := filepath.Join(base, name)
			label, err := os.ReadFile(filepath.Join(dir, "name"))
			if err != nil || strings.TrimSpace(string(label)) != "uncore" {
				continue
			}
			if r, ok := readPowercapZone(dir); ok {
				return r, true
			}
		}
	}
	return readMSREnergy(msrDevice, 0x606, 0x641)
}

func readPowercapZone(dir string) (RAPLReading, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "energy_uj"))
	if err != nil {
		return RAPLReading{}, false
	}
	energy, err := ParseEnergyUj(string(raw))
	if err != nil {
		return RAPLReading{}, false
	}
	var maxRange uint64
	if maxRaw, err := os.ReadFile(filepath.Join(dir, "max_energy_range_uj")); err == nil {
		maxRange, _ = ParseEnergyUj(string(maxRaw))
	}
	return RAPLReading{EnergyUj: energy, MaxRangeUj: maxRange}, true
}

func readMSREnergy(dev string, unitAddr, energyAddr int64) (RAPLReading, bool) {
	f, err := os.Open(dev)
	if err != nil {
		return RAPLReading{}, false
	}
	defer f.Close()
	unit, err := readMSR(f, unitAddr)
	if err != nil {
		return RAPLReading{}, false
	}
	esu := (unit >> 8) & 0x1f
	if esu == 0 {
		return RAPLReading{}, false
	}
	raw, err := readMSR(f, energyAddr)
	if err != nil {
		return RAPLReading{}, false
	}
	unitUj := 1e6 / math.Exp2(float64(esu))
	return RAPLReading{
		EnergyUj:   uint64(float64(raw&0xffffffff) * unitUj),
		MaxRangeUj: uint64(math.Exp2(32) * unitUj),
	}, true
}

func readMSR(f *os.File, addr int64) (uint64, error) {
	var buf [8]byte
	if _, err := f.ReadAt(buf[:], addr); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(buf[:]), nil
}
