package metrics

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

type Process struct {
	PID                int32    `json:"pid"`
	Start              int64    `json:"start"`
	Name               string   `json:"name"`
	Cmdline            string   `json:"cmdline"`
	User               string   `json:"user"`
	CPUPercent         float64  `json:"cpu_percent"`
	ChildrenCPUPercent float64  `json:"children_cpu_percent"`
	MemBytes           uint64   `json:"mem_bytes"`
	LastCPU            int      `json:"last_cpu"`
	CoreType           string   `json:"core_type"`
	CPUAffinity        string   `json:"cpu_affinity"`
	VMCores            *VMCores `json:"vm_cores,omitempty"`
	Threads            int      `json:"threads"`
	ReadBps            *float64 `json:"read_bps"`
	WriteBps           *float64 `json:"write_bps"`
	Top                []string `json:"top"`
}

type ProcCPU struct {
	TotalSecs float64
	CreateMs  int64
	IO        *ProcIO
	ChildSecs float64
	PPID      int32
}

type ProcIO struct {
	Read, Write uint64
}

func readProcIO(procPath string, pid int32) *ProcIO {
	data, err := os.ReadFile(filepath.Join(procPath, strconv.Itoa(int(pid)), "io"))
	if err != nil {
		return nil
	}
	var io ProcIO
	var seenR, seenW bool
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "read_bytes":
			io.Read, seenR = n, true
		case "write_bytes":
			io.Write, seenW = n, true
		}
	}
	if !seenR || !seenW {
		return nil
	}
	return &io
}

func ioDeltaBps(prev, cur uint64, elapsed time.Duration) float64 {
	if elapsed <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / elapsed.Seconds()
}

func cpuDeltaPercent(prevTotal, curTotal float64, elapsed time.Duration) float64 {
	if elapsed <= 0 || curTotal < prevTotal {
		return 0
	}
	return (curTotal - prevTotal) / elapsed.Seconds() * 100
}

func readLastCPU(procPath string, pid int32) int {
	data, err := os.ReadFile(filepath.Join(procPath, strconv.Itoa(int(pid)), "stat"))
	if err != nil {
		return -1
	}
	s := string(data)
	rp := strings.LastIndexByte(s, ')')
	if rp < 0 {
		return -1
	}
	fields := strings.Fields(s[rp+1:])
	if len(fields) <= 36 {
		return -1
	}
	n, err := strconv.Atoi(fields[36])
	if err != nil {
		return -1
	}
	return n
}

type VMCores struct {
	VCPU     string `json:"vcpu"`
	OneToOne bool   `json:"one_to_one"`
	Emulator string `json:"emulator"`
	IOThread string `json:"iothread"`
	Other    string `json:"other"`
}

var vcpuThread = regexp.MustCompile(`^CPU \d+/`)

// <pid>/status describes only the main thread; the vCPU threads of a pinned VM run on other cores.
func readAffinity(procPath string, pid int32, totalCores int) (string, *VMCores) {
	dir := filepath.Join(procPath, strconv.Itoa(int(pid)))
	type roleList struct{ role, list string }
	seen := map[roleList]bool{}
	lists := map[string]bool{}
	cores := map[string][]int{}
	vcpus, single := 0, true
	if tasks, err := os.ReadDir(filepath.Join(dir, "task")); err == nil {
		for _, t := range tasks {
			name, list := readThreadStatus(filepath.Join(dir, "task", t.Name(), "status"))
			role := qemuThreadRole(name)
			if list == "" || role == "" {
				continue
			}
			if role == RoleVCPU {
				vcpus++
			}
			if seen[roleList{role, list}] {
				continue
			}
			seen[roleList{role, list}] = true
			lists[list] = true
			parsed := parseCPUList(list)
			cores[role] = append(cores[role], parsed...)
			if role == RoleVCPU {
				single = single && len(parsed) == 1
			}
		}
	}
	if len(lists) == 0 {
		_, list := readThreadStatus(filepath.Join(dir, "status"))
		return coreList(parseCPUList(list), totalCores), nil
	}
	aux := slices.Concat(cores[RoleEmulator], cores[RoleIOThread])
	affinity := coreList(slices.Concat(cores[RoleVCPU], aux), totalCores)
	if vcpus == 0 || len(lists) < 2 {
		return affinity, nil
	}
	vcpu := uniqueCores(cores[RoleVCPU])
	other := slices.DeleteFunc(uniqueCores(aux), func(c int) bool { return slices.Contains(vcpu, c) })
	return affinity, &VMCores{
		VCPU:     coreList(vcpu, totalCores),
		OneToOne: single && len(vcpu) == vcpus,
		Emulator: coreList(cores[RoleEmulator], totalCores),
		IOThread: coreList(cores[RoleIOThread], totalCores),
		Other:    formatCPUList(other),
	}
}

func readThreadStatus(path string) (name, allowed string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(line, "Name:"); ok {
			name = strings.TrimSpace(rest)
		} else if rest, ok := strings.CutPrefix(line, "Cpus_allowed_list:"); ok {
			return name, strings.TrimSpace(rest)
		}
	}
	return name, ""
}

func uniqueCores(cores []int) []int {
	out := slices.Clone(cores)
	slices.Sort(out)
	return slices.Compact(out)
}

func coreList(cores []int, totalCores int) string {
	cores = uniqueCores(cores)
	if totalCores > 0 && len(cores) >= totalCores {
		return "all"
	}
	return formatCPUList(cores)
}

func formatCPUList(cores []int) string {
	var parts []string
	for i := 0; i < len(cores); {
		j := i
		for j+1 < len(cores) && cores[j+1] == cores[j]+1 {
			j++
		}
		part := strconv.Itoa(cores[i])
		if j > i {
			part += "-" + strconv.Itoa(cores[j])
		}
		parts = append(parts, part)
		i = j + 1
	}
	return strings.Join(parts, ",")
}

var procSortKeys = []struct {
	key string
	val func(Process) float64
}{
	{"cpu", func(p Process) float64 { return p.CPUPercent }},
	{"ram", func(p Process) float64 { return float64(p.MemBytes) }},
	{"read", func(p Process) float64 { return derefOr0(p.ReadBps) }},
	{"write", func(p Process) float64 { return derefOr0(p.WriteBps) }},
}

func derefOr0(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func selectTop(procs []Process, n int) []Process {
	if n <= 0 {
		return nil
	}
	idx := make(map[int32]int)
	var out []Process
	for _, sk := range procSortKeys {
		sorted := append([]Process(nil), procs...)
		sort.Slice(sorted, func(i, j int) bool {
			a, b := sk.val(sorted[i]), sk.val(sorted[j])
			if a != b {
				return a > b
			}
			return sorted[i].PID < sorted[j].PID
		})
		if len(sorted) > n {
			sorted = sorted[:n]
		}
		for _, p := range sorted {
			i, ok := idx[p.PID]
			if !ok {
				i = len(out)
				idx[p.PID] = i
				p.Top = nil
				out = append(out, p)
			}
			out[i].Top = append(out[i].Top, sk.key)
		}
	}
	return out
}

func collectProcessesPortable(ctx context.Context, prev map[int32]ProcCPU, elapsed time.Duration, topN int, procPath string, coreTypes []string) ([]Process, map[int32]ProcCPU, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	next := make(map[int32]ProcCPU, len(procs))

	byPID := make(map[int32]*process.Process, len(procs))
	stubs := make([]Process, 0, len(procs))
	for _, p := range procs {
		times, err := p.TimesWithContext(ctx)
		if err != nil {
			continue
		}
		total := times.User + times.System
		createMs, _ := p.CreateTimeWithContext(ctx)
		io := readProcIO(procPath, p.Pid)
		next[p.Pid] = ProcCPU{TotalSecs: total, CreateMs: createMs, IO: io}

		if topN <= 0 {
			continue
		}
		stub := Process{PID: p.Pid}
		if mi, err := p.MemoryInfoWithContext(ctx); err == nil && mi != nil {
			stub.MemBytes = mi.RSS
		}
		pv, seen := prev[p.Pid]
		seen = seen && pv.CreateMs == createMs
		if seen {
			stub.CPUPercent = cpuDeltaPercent(pv.TotalSecs, total, elapsed)
		}
		if io != nil {
			var r, w float64
			if seen && pv.IO != nil {
				r = ioDeltaBps(pv.IO.Read, io.Read, elapsed)
				w = ioDeltaBps(pv.IO.Write, io.Write, elapsed)
			}
			stub.ReadBps, stub.WriteBps = &r, &w
		}
		byPID[p.Pid] = p
		stubs = append(stubs, stub)
	}

	top := selectTop(stubs, topN)
	for i := range top {
		p := byPID[top[i].PID]
		top[i].Name, _ = p.NameWithContext(ctx)
		top[i].Cmdline, _ = p.CmdlineWithContext(ctx)
		top[i].User, _ = p.UsernameWithContext(ctx)
		last := readLastCPU(procPath, top[i].PID)
		top[i].LastCPU = last
		if last >= 0 && last < len(coreTypes) {
			top[i].CoreType = coreTypes[last]
		}
		top[i].CPUAffinity, top[i].VMCores = readAffinity(procPath, top[i].PID, len(coreTypes))
	}
	return top, next, nil
}
