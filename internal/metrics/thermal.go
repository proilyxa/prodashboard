package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var cpuHwmonNames = map[string]bool{
	"coretemp":    true,
	"k10temp":     true,
	"k8temp":      true,
	"zenpower":    true,
	"cpu_thermal": true,
}

func parseMilliCelsius(s string) (float64, error) {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, err
	}
	return n / 1000.0, nil
}

func ReadCPUTemp(sysRoot string) (float64, bool) {
	base := filepath.Join(sysRoot, "class", "hwmon")
	hwmons, err := os.ReadDir(base)
	if err != nil {
		return 0, false
	}
	maxTemp := 0.0
	found := false
	for _, hw := range hwmons {
		dir := filepath.Join(base, hw.Name())
		nameRaw, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil {
			continue
		}
		if !cpuHwmonNames[strings.TrimSpace(string(nameRaw))] {
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			n := f.Name()
			if !strings.HasPrefix(n, "temp") || !strings.HasSuffix(n, "_input") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				continue
			}
			t, err := parseMilliCelsius(string(raw))
			if err != nil {
				continue
			}
			if !found || t > maxTemp {
				maxTemp = t
				found = true
			}
		}
	}
	return maxTemp, found
}
