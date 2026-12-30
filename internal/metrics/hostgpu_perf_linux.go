package metrics

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type enginePerf struct {
	busy, freq, awake      []int
	prevBusy, prevF, prevA []uint64
	at                     time.Time
}

const minAwakeShare = 0.01

func openEnginePerf(sysPath, slot string, integrated bool) (*enginePerf, error) {
	devs := filepath.Join(sysPath, "bus", "event_source", "devices")
	names := []string{"i915_" + strings.ReplaceAll(slot, ":", "_")}
	if integrated {
		names = append(names, "i915")
	}
	var pmu string
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(devs, n, "type")); err == nil {
			pmu = filepath.Join(devs, n)
			break
		}
	}
	if pmu == "" {
		return nil, errors.New("no i915 PMU")
	}
	typ, ok := readUint(filepath.Join(pmu, "type"))
	if !ok {
		return nil, errors.New("bad PMU type")
	}
	cpu := 0
	if m := strings.TrimSpace(readString(filepath.Join(pmu, "cpumask"))); m != "" {
		first, _, _ := strings.Cut(strings.Split(m, ",")[0], "-")
		if v, err := strconv.Atoi(first); err == nil {
			cpu = v
		}
	}
	events, err := os.ReadDir(filepath.Join(pmu, "events"))
	if err != nil {
		return nil, err
	}
	p := &enginePerf{}
	var lastErr error
	open := func(name string) (int, bool) {
		cfg, ok := parsePerfConfig(readString(filepath.Join(pmu, "events", name)))
		if !ok {
			return 0, false
		}
		attr := unix.PerfEventAttr{
			Type:   uint32(typ),
			Size:   uint32(unsafe.Sizeof(unix.PerfEventAttr{})),
			Config: cfg,
		}
		fd, err := unix.PerfEventOpen(&attr, -1, cpu, -1, unix.PERF_FLAG_FD_CLOEXEC)
		if err != nil {
			lastErr = err
			return 0, false
		}
		return fd, true
	}
	for _, e := range events {
		name := e.Name()
		if strings.Contains(name, ".") {
			continue
		}
		switch {
		case strings.Contains(name, "-busy"):
			if fd, ok := open(name); ok {
				p.busy = append(p.busy, fd)
			}
		case strings.HasPrefix(name, "actual-frequency"):
			awakeName := "software-gt-awake-time" + strings.TrimPrefix(name, "actual-frequency")
			if _, err := os.Stat(filepath.Join(pmu, "events", awakeName)); err != nil {
				continue
			}
			f, ok1 := open(name)
			a, ok2 := open(awakeName)
			if ok1 && ok2 {
				p.freq, p.awake = append(p.freq, f), append(p.awake, a)
				continue
			}
			if ok1 {
				_ = unix.Close(f)
			}
			if ok2 {
				_ = unix.Close(a)
			}
		}
	}
	if len(p.busy) == 0 {
		p.close()
		if lastErr == nil {
			lastErr = errors.New("no engine busy events")
		}
		return nil, fmt.Errorf("perf_event_open: %w", lastErr)
	}
	return p, nil
}

func parsePerfConfig(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	v, ok := strings.CutPrefix(s, "config=")
	if !ok || strings.Contains(v, ",") {
		return 0, false
	}
	cfg, err := strconv.ParseUint(v, 0, 64)
	return cfg, err == nil
}

func readCounters(fds []int) ([]uint64, bool) {
	out := make([]uint64, len(fds))
	var buf [8]byte
	for i, fd := range fds {
		if n, err := unix.Read(fd, buf[:]); err != nil || n != 8 {
			return nil, false
		}
		out[i] = binary.NativeEndian.Uint64(buf[:])
	}
	return out, true
}

func (p *enginePerf) sample(now time.Time) (busy, freq *float64) {
	curBusy, ok1 := readCounters(p.busy)
	curFreq, ok2 := readCounters(p.freq)
	curAwake, ok3 := readCounters(p.awake)
	if !ok1 || !ok2 || !ok3 {
		p.prevBusy, p.prevF, p.prevA = nil, nil, nil
		return nil, nil
	}
	prevBusy, prevFreq, prevAwake, prevAt := p.prevBusy, p.prevF, p.prevA, p.at
	p.prevBusy, p.prevF, p.prevA, p.at = curBusy, curFreq, curAwake, now
	if prevBusy == nil {
		return nil, nil
	}
	dt := now.Sub(prevAt)
	if dt <= 0 {
		return nil, nil
	}
	var busiest float64
	for i := range curBusy {
		if curBusy[i] < prevBusy[i] {
			continue
		}
		if pct := float64(curBusy[i]-prevBusy[i]) / float64(dt.Nanoseconds()) * 100; pct > busiest {
			busiest = pct
		}
	}
	busiest = clampPct(busiest)
	busy = &busiest
	if len(curFreq) > 0 {
		var top float64
		for i := range curFreq {
			if curFreq[i] < prevFreq[i] || curAwake[i] < prevAwake[i] {
				continue
			}
			awake := time.Duration(curAwake[i] - prevAwake[i])
			if awake.Seconds() < dt.Seconds()*minAwakeShare {
				continue
			}
			if mhz := float64(curFreq[i]-prevFreq[i]) / awake.Seconds(); mhz > top {
				top = mhz
			}
		}
		freq = &top
	}
	return busy, freq
}

func (p *enginePerf) close() {
	for _, fds := range [][]int{p.busy, p.freq, p.awake} {
		for _, fd := range fds {
			_ = unix.Close(fd)
		}
	}
	p.busy, p.freq, p.awake = nil, nil, nil
}
