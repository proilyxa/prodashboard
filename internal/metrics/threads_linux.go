package metrics

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

var bootTicks = func() (int64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return int64(float64(ts.Nano()) / 1e9 * procClockTicks), nil
}

func SampleThreads(ctx context.Context, procPath string, pid int32, start int64, window time.Duration, topN int, coreTypes []string) (ProcessThreads, error) {
	opened, err := bootTicks()
	if err != nil {
		return ProcessThreads{}, err
	}
	before, _, err := readThreads(ctx, procPath, pid, start)
	if err != nil {
		return ProcessThreads{}, err
	}
	since := time.Now()
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ProcessThreads{}, ctx.Err()
	case <-timer.C:
	}
	after, rows, err := readThreads(ctx, procPath, pid, start)
	if err != nil {
		return ProcessThreads{}, err
	}
	elapsed := time.Since(since)
	threads := make([]Thread, 0, len(rows))
	for _, r := range rows {
		cur := after[r.PID]
		old, seen := before[r.PID]
		if !seen || old.CreateMs != cur.CreateMs {
			if cur.CreateMs < opened {
				continue
			}
			old = ProcCPU{}
		}
		t := Thread{TID: r.PID, Name: r.Name, LastCPU: r.LastCPU, CPUPercent: cpuDeltaPercent(old.TotalSecs, cur.TotalSecs, elapsed)}
		if r.LastCPU >= 0 && r.LastCPU < len(coreTypes) {
			t.CoreType = coreTypes[r.LastCPU]
		}
		threads = append(threads, t)
	}
	sort.Slice(threads, func(i, j int) bool {
		if threads[i].CPUPercent != threads[j].CPUPercent {
			return threads[i].CPUPercent > threads[j].CPUPercent
		}
		return threads[i].TID < threads[j].TID
	})
	return ProcessThreads{Total: len(rows), Threads: threads[:min(topN, len(threads))]}, nil
}

func readThreads(ctx context.Context, procPath string, pid int32, start int64) (map[int32]ProcCPU, []Process, error) {
	dir := filepath.Join(procPath, strconv.Itoa(int(pid)), "task")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	times := make(map[int32]ProcCPU, len(entries))
	rows := make([]Process, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		tid, err := strconv.ParseInt(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), "stat"))
		if err != nil {
			continue
		}
		row, state, err := parseProcStat(data, int32(tid))
		if err != nil {
			continue
		}
		times[int32(tid)] = state
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, nil, os.ErrNotExist
	}
	if main, ok := times[pid]; start != 0 && (!ok || main.CreateMs != start) {
		return nil, nil, os.ErrNotExist
	}
	return times, rows, nil
}
