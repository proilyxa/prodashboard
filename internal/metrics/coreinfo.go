package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Core struct {
	Index       int      `json:"index"`
	Type        string   `json:"type"`
	LoadPercent float64  `json:"load_percent"`
	FreqMHz     float64  `json:"freq_mhz"`
	TempCelsius *float64 `json:"temp_celsius"`
	TempApprox  bool     `json:"temp_approx"`
}

func HostCoreCount(sysRoot string) int {
	return len(parseCPUList(readSysTrim(filepath.Join(sysRoot, "devices", "system", "cpu", "online"))))
}

func parseCPUList(s string) []int {
	var out []int
	for _, part := range strings.Split(strings.TrimSpace(s), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if lo, hi, ok := strings.Cut(part, "-"); ok {
			a, err1 := strconv.Atoi(strings.TrimSpace(lo))
			b, err2 := strconv.Atoi(strings.TrimSpace(hi))
			if err1 != nil || err2 != nil {
				continue
			}
			for i := a; i <= b; i++ {
				out = append(out, i)
			}
		} else if n, err := strconv.Atoi(part); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func readSysTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func coreTypes(sysRoot string, n int) []string {
	types := make([]string, n)

	pCPUs := parseCPUList(readSysTrim(filepath.Join(sysRoot, "devices", "cpu_core", "cpus")))
	eCPUs := parseCPUList(readSysTrim(filepath.Join(sysRoot, "devices", "cpu_atom", "cpus")))
	if len(pCPUs) > 0 || len(eCPUs) > 0 {
		for _, i := range pCPUs {
			if i >= 0 && i < n {
				types[i] = "P"
			}
		}
		for _, i := range eCPUs {
			if i >= 0 && i < n {
				types[i] = "E"
			}
		}
		return types
	}

	maxFreqs := make([]float64, n)
	var overallMax float64
	any := false
	for i := 0; i < n; i++ {
		p := filepath.Join(sysRoot, "devices", "system", "cpu", "cpu"+strconv.Itoa(i), "cpufreq", "cpuinfo_max_freq")
		if v, err := strconv.ParseFloat(readSysTrim(p), 64); err == nil && v > 0 {
			maxFreqs[i] = v
			any = true
			if v > overallMax {
				overallMax = v
			}
		}
	}
	if !any || overallMax <= 0 {
		return types
	}
	hybrid := false
	for i := 0; i < n; i++ {
		if maxFreqs[i] > 0 && maxFreqs[i] < overallMax {
			hybrid = true
			break
		}
	}
	if !hybrid {
		return types
	}
	for i := 0; i < n; i++ {
		if maxFreqs[i] <= 0 {
			continue
		}
		if maxFreqs[i] >= overallMax {
			types[i] = "P"
		} else {
			types[i] = "E"
		}
	}
	return types
}

func coreTemps(sysRoot string, n int, coreToPhys map[int]int) (temps []*float64, approx []bool) {
	temps = make([]*float64, n)
	approx = make([]bool, n)

	physTemp := map[int]float64{}
	var pkg *float64
	pkgFound := false

	base := filepath.Join(sysRoot, "class", "hwmon")
	hwmons, err := os.ReadDir(base)
	if err != nil {
		return temps, approx
	}
	for _, hw := range hwmons {
		dir := filepath.Join(base, hw.Name())
		if readSysTrim(filepath.Join(dir, "name")) != "coretemp" {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			name := f.Name()
			if !strings.HasPrefix(name, "temp") || !strings.HasSuffix(name, "_label") {
				continue
			}
			label := readSysTrim(filepath.Join(dir, name))
			inputFile := strings.TrimSuffix(name, "_label") + "_input"
			milli, err := strconv.ParseFloat(readSysTrim(filepath.Join(dir, inputFile)), 64)
			if err != nil {
				continue
			}
			c := milli / 1000.0
			if rest, ok := strings.CutPrefix(label, "Core "); ok {
				if phys, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
					physTemp[phys] = c
				}
			} else if strings.HasPrefix(label, "Package id ") {
				if !pkgFound || c > *pkg {
					v := c
					pkg = &v
					pkgFound = true
				}
			}
		}
	}

	for i := 0; i < n; i++ {
		phys, ok := coreToPhys[i]
		if ok {
			if c, has := physTemp[phys]; has {
				v := c
				temps[i] = &v
				approx[i] = false
				continue
			}
		}
		if pkgFound {
			v := *pkg
			temps[i] = &v
			approx[i] = true
		}
	}
	return temps, approx
}

type CoreTopology struct {
	N          int
	Types      []string
	CoreToPhys map[int]int
}

func BuildCoreTopology(sysRoot string, n int) CoreTopology {
	t := CoreTopology{N: n, Types: coreTypes(sysRoot, n), CoreToPhys: map[int]int{}}
	for i := 0; i < n; i++ {
		p := filepath.Join(sysRoot, "devices", "system", "cpu", "cpu"+strconv.Itoa(i), "topology", "core_id")
		if v, err := strconv.Atoi(readSysTrim(p)); err == nil {
			t.CoreToPhys[i] = v
		} else {
			t.CoreToPhys[i] = i
		}
	}
	return t
}

func CollectCores(sysRoot, procRoot string, topo CoreTopology, perCoreLoad []float64) []Core {
	n := topo.N
	temps, approx := coreTemps(sysRoot, n, topo.CoreToPhys)
	cores := make([]Core, n)
	noFreq := true
	for i := 0; i < n; i++ {
		c := Core{Index: i}
		if i < len(topo.Types) {
			c.Type = topo.Types[i]
		}
		if i < len(perCoreLoad) {
			c.LoadPercent = perCoreLoad[i]
		}
		freqKHz := readSysTrim(filepath.Join(sysRoot, "devices", "system", "cpu", "cpu"+strconv.Itoa(i), "cpufreq", "scaling_cur_freq"))
		if v, err := strconv.ParseFloat(freqKHz, 64); err == nil && v > 0 {
			c.FreqMHz = v / 1000.0
			noFreq = false
		}
		c.TempCelsius = temps[i]
		c.TempApprox = approx[i]
		cores[i] = c
	}
	if noFreq {
		for i, mhz := range cpuinfoFreqs(readSysTrim(filepath.Join(procRoot, "cpuinfo"))) {
			if i >= 0 && i < n {
				cores[i].FreqMHz = mhz
			}
		}
	}
	return cores
}

// "cpu MHz" is real only when the CPU has APERF/MPERF; otherwise it is a constant nominal value.
func cpuinfoFreqs(cpuinfo string) map[int]float64 {
	freqs := map[int]float64{}
	core, mhz := -1, 0.0
	for _, line := range strings.Split(cpuinfo, "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "processor":
			core, mhz = -1, 0
			if n, err := strconv.Atoi(v); err == nil {
				core = n
			}
		case "cpu MHz":
			mhz, _ = strconv.ParseFloat(v, 64)
		case "flags":
			if core >= 0 && mhz > 0 && strings.Contains(" "+v+" ", " aperfmperf ") {
				freqs[core] = mhz
			}
		}
	}
	return freqs
}
