package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/tklauser/go-sysconf"
)

var procClockTicks = func() float64 {
	n, err := sysconf.Sysconf(sysconf.SC_CLK_TCK)
	if err != nil || n <= 0 {
		return 100
	}
	return float64(n)
}()

func CollectProcessesDelta(ctx context.Context, prev map[int32]ProcCPU, elapsed time.Duration, topN int, procPath string, coreTypes []string) ([]Process, map[int32]ProcCPU, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(procPath)
	if err != nil {
		return nil, nil, err
	}
	next := make(map[int32]ProcCPU, len(entries))
	newbornFrom, trackNewborn := newbornThreshold(prev)
	var stubs []Process
	if topN > 0 {
		stubs = make([]Process, 0, len(entries))
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		pid, err := strconv.ParseInt(entry.Name(), 10, 32)
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procPath, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		stub, state, err := parseProcStat(data, int32(pid))
		if err != nil {
			continue
		}
		state.IO = readProcIO(procPath, int32(pid))
		next[int32(pid)] = state
		if topN <= 0 {
			continue
		}
		old, seen := prev[int32(pid)]
		seen = seen && old.CreateMs == state.CreateMs
		// A process born after the previous poll spent all of its CPU time inside this window.
		if !seen && trackNewborn && state.CreateMs >= newbornFrom {
			old, seen = ProcCPU{CreateMs: state.CreateMs, IO: &ProcIO{}}, true
		}
		if seen {
			stub.CPUPercent = cpuDeltaPercent(old.TotalSecs, state.TotalSecs, elapsed)
		}
		if state.IO != nil {
			var r, w float64
			if seen && old.IO != nil {
				r = ioDeltaBps(old.IO.Read, state.IO.Read, elapsed)
				w = ioDeltaBps(old.IO.Write, state.IO.Write, elapsed)
			}
			stub.ReadBps, stub.WriteBps = &r, &w
		}
		if stub.LastCPU >= 0 && stub.LastCPU < len(coreTypes) {
			stub.CoreType = coreTypes[stub.LastCPU]
		}
		stubs = append(stubs, stub)
	}
	addChildrenCPU(stubs, prev, next, elapsed, trackNewborn, newbornFrom)
	top := selectTop(stubs, topN)
	for i := range top {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		p := &process.Process{Pid: top[i].PID}
		args, _ := p.CmdlineSliceWithContext(ctx)
		top[i].Cmdline = strings.Join(args, " ")
		top[i].Name = fullProcessName(top[i].Name, args)
		top[i].User, _ = p.UsernameWithContext(ctx)
		top[i].CPUAffinity, top[i].VMCores = readAffinity(procPath, top[i].PID, len(coreTypes))
	}
	return top, next, nil
}

func parseProcStat(data []byte, pid int32) (Process, ProcCPU, error) {
	s := string(data)
	lp, rp := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	invalid := func() (Process, ProcCPU, error) {
		return Process{}, ProcCPU{}, fmt.Errorf("invalid stat for pid %d", pid)
	}
	if lp < 1 || rp <= lp {
		return invalid()
	}
	got, err := strconv.ParseInt(strings.TrimSpace(s[:lp]), 10, 32)
	if err != nil || int32(got) != pid {
		return invalid()
	}
	fields := strings.Fields(s[rp+1:])
	if len(fields) <= 36 {
		return invalid()
	}
	ppid, e0 := strconv.ParseInt(fields[1], 10, 32)
	user, e1 := strconv.ParseUint(fields[11], 10, 64)
	system, e2 := strconv.ParseUint(fields[12], 10, 64)
	cuser, e6 := strconv.ParseInt(fields[13], 10, 64)
	csystem, e7 := strconv.ParseInt(fields[14], 10, 64)
	start, e3 := strconv.ParseUint(fields[19], 10, 64)
	rss, e4 := strconv.ParseInt(fields[21], 10, 64)
	last, e5 := strconv.Atoi(fields[36])
	if e0 != nil || e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || e7 != nil {
		return invalid()
	}
	threads, _ := strconv.Atoi(fields[17])
	p := Process{PID: pid, Start: int64(start), Name: s[lp+1 : rp], LastCPU: last, Threads: threads}
	if rss > 0 {
		p.MemBytes = uint64(rss) * uint64(os.Getpagesize())
	}
	return p, ProcCPU{
		TotalSecs: (float64(user) + float64(system)) / procClockTicks,
		ChildSecs: float64(max(cuser+csystem, 0)) / procClockTicks,
		CreateMs:  int64(start),
		PPID:      int32(ppid),
	}, nil
}

func newbornThreshold(prev map[int32]ProcCPU) (int64, bool) {
	if len(prev) == 0 {
		return 0, false
	}
	var newest int64
	for _, st := range prev {
		newest = max(newest, st.CreateMs)
	}
	return newest, true
}

// wait() adds a child's whole CPU time to its parent; the part already shown for the child
// itself is subtracted.
func addChildrenCPU(stubs []Process, prev, next map[int32]ProcCPU, elapsed time.Duration, trackNewborn bool, newbornFrom int64) {
	if len(prev) == 0 || elapsed <= 0 {
		return
	}
	alive := func(pid int32) bool {
		cur, ok := next[pid]
		old, was := prev[pid]
		return ok && was && cur.CreateMs == old.CreateMs
	}
	shown := make(map[int32]float64)
	for pid, old := range prev {
		if alive(pid) {
			continue
		}
		anc := old.PPID
		for depth := 0; depth < 64 && anc > 0; depth++ {
			if alive(anc) {
				shown[anc] += old.TotalSecs + old.ChildSecs
				break
			}
			p, ok := prev[anc]
			if !ok {
				break
			}
			anc = p.PPID
		}
	}
	for i := range stubs {
		cur := next[stubs[i].PID]
		var base float64
		switch {
		case alive(stubs[i].PID):
			base = prev[stubs[i].PID].ChildSecs
		case trackNewborn && cur.CreateMs >= newbornFrom:
			base = 0
		default:
			continue
		}
		secs := cur.ChildSecs - base - shown[stubs[i].PID]
		if secs <= 0 {
			continue
		}
		pct := secs / elapsed.Seconds() * 100
		stubs[i].ChildrenCPUPercent = pct
		stubs[i].CPUPercent += pct
	}
}

func fullProcessName(comm string, args []string) string {
	if len(comm) == 15 && len(args) > 0 {
		name := filepath.Base(args[0])
		if strings.HasPrefix(name, comm) {
			return name
		}
	}
	return comm
}
