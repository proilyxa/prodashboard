package metrics

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var memTempHwmonNames = map[string]bool{
	"spd5118": true,
	"jc42":    true,
}

func ReadMemTemp(sysRoot string) (float64, bool) {
	base := filepath.Join(sysRoot, "class", "hwmon")
	hwmons, err := os.ReadDir(base)
	if err != nil {
		return 0, false
	}
	maxC := 0.0
	found := false
	for _, hw := range hwmons {
		dir := filepath.Join(base, hw.Name())
		if !memTempHwmonNames[readSysTrim(filepath.Join(dir, "name"))] {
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
			milli, err := strconv.ParseFloat(readSysTrim(filepath.Join(dir, n)), 64)
			if err != nil {
				continue
			}
			c := milli / 1000.0
			if !found || c > maxC {
				maxC = c
				found = true
			}
		}
	}
	return maxC, found
}

func parseDmidecodeMemSpeed(out []byte) (float64, bool) {
	var best float64
	found := false
	sc := bufio.NewScanner(bytes.NewReader(out))
	var configured, speed float64
	var haveCfg, haveSpd bool
	flush := func() {
		v := 0.0
		switch {
		case haveCfg:
			v = configured
		case haveSpd:
			v = speed
		default:
			return
		}
		if v > 0 && (!found || v > best) {
			best = v
			found = true
		}
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "Memory Device" {
			flush()
			configured, speed, haveCfg, haveSpd = 0, 0, false, false
			continue
		}
		if v, ok := strings.CutPrefix(line, "Configured Memory Speed:"); ok {
			if n, ok := parseMTps(v); ok {
				configured, haveCfg = n, true
			}
		} else if v, ok := strings.CutPrefix(line, "Speed:"); ok {
			if n, ok := parseMTps(v); ok {
				speed, haveSpd = n, true
			}
		}
	}
	flush()
	return best, found
}

func parseMTps(s string) (float64, bool) {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func ReadMemSpeed(ctx context.Context) (float64, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "dmidecode", "-t", "memory").Output()
	if err != nil || len(out) == 0 {
		return 0, false
	}
	return parseDmidecodeMemSpeed(out)
}
