package metrics

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	RoleVCPU     = "vcpu"
	RoleIOThread = "iothread"
	RoleEmulator = "emulator"
)

type VMReport struct {
	Cores []HostCore `json:"cores"`
	VMs   []VM       `json:"vms"`
}

type HostCore struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
}

func HostCores(sysRoot string) []HostCore {
	ids := parseCPUList(readSysTrim(filepath.Join(sysRoot, "devices", "system", "cpu", "online")))
	if len(ids) == 0 {
		return nil
	}
	types := coreTypes(sysRoot, slices.Max(ids)+1)
	out := make([]HostCore, len(ids))
	for i, id := range ids {
		out[i] = HostCore{ID: id, Type: types[id]}
	}
	return out
}

type VM struct {
	PID         int32    `json:"pid"`
	Name        string   `json:"name"`
	VCPUs       int      `json:"vcpus"`
	Cells       []VMCell `json:"cells"`
	CPUPercent  *float64 `json:"cpu_percent"`
	WaitPercent *float64 `json:"wait_percent"`
	WaitVCPU    int      `json:"wait_vcpu"`
}

type VMCell struct {
	Core  int    `json:"core"`
	Role  string `json:"role"`
	VCPUs []int  `json:"vcpus"`
}

type vmThread struct {
	tid   int32
	role  string
	index int
	cores []int
	wait  int64
	at    time.Time
}

func SampleVMs(ctx context.Context, procPath string, window time.Duration, cores []HostCore) (VMReport, error) {
	if cores == nil {
		cores = []HostCore{}
	}
	report := VMReport{Cores: cores, VMs: []VM{}}
	entries, err := os.ReadDir(procPath)
	if err != nil {
		return report, err
	}
	type sample struct {
		threads []vmThread
		cpu     procTimes
	}
	var samples []sample
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return VMReport{}, err
		}
		pid, err := strconv.ParseInt(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		dir := filepath.Join(procPath, e.Name())
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil || !isQEMU(strings.TrimSpace(string(comm))) {
			continue
		}
		cmdline, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		if len(cmdline) == 0 {
			continue
		}
		cpu, ok := readProcTimes(dir)
		ts := readVMThreads(ctx, dir, cores)
		if !ok || len(ts) == 0 {
			continue
		}
		vm := VM{PID: int32(pid), Name: qemuGuestName(cmdline), Cells: vmCells(ts)}
		if vm.Name == "" {
			vm.Name = fmt.Sprintf("VM %d", pid)
		}
		for _, t := range ts {
			if t.role == RoleVCPU {
				vm.VCPUs++
			}
		}
		report.VMs = append(report.VMs, vm)
		samples = append(samples, sample{ts, cpu})
	}
	if len(report.VMs) == 0 {
		return report, nil
	}

	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return VMReport{}, ctx.Err()
	case <-timer.C:
	}
	alive := report.VMs[:0]
	for i, vm := range report.VMs {
		if err := ctx.Err(); err != nil {
			return VMReport{}, err
		}
		dir := filepath.Join(procPath, strconv.Itoa(int(vm.PID)))
		cur, ok := readProcTimes(dir)
		if !ok || cur.start != samples[i].cpu.start {
			continue
		}
		cpu := cpuDeltaPercent(samples[i].cpu.secs, cur.secs, cur.at.Sub(samples[i].cpu.at))
		vm.CPUPercent = &cpu
		measureWait(&vm, samples[i].threads, filepath.Join(dir, "task"))
		alive = append(alive, vm)
	}
	report.VMs = alive
	slices.SortFunc(report.VMs, func(a, b VM) int {
		return cmp.Or(cmp.Compare(firstCore(a), firstCore(b)), cmp.Compare(a.Name, b.Name), cmp.Compare(a.PID, b.PID))
	})
	return report, nil
}

func firstCore(vm VM) int {
	if len(vm.Cells) == 0 {
		return int(^uint(0) >> 1)
	}
	return vm.Cells[0].Core
}

func isQEMU(comm string) bool {
	return strings.HasPrefix(comm, "qemu-system") || strings.HasPrefix(comm, "qemu:") || comm == "qemu-kvm" || comm == "kvm"
}

func qemuGuestName(cmdline []byte) string {
	args := strings.Split(string(cmdline), "\x00")
	for i, a := range args {
		if (a != "-name" && a != "--name") || i+1 >= len(args) {
			continue
		}
		const comma = "\x00"
		name, _, _ := strings.Cut(strings.ReplaceAll(args[i+1], ",,", comma), ",")
		return strings.ReplaceAll(strings.TrimPrefix(name, "guest="), comma, ",")
	}
	return ""
}

type procTimes struct {
	secs  float64
	start string
	at    time.Time
}

func readProcTimes(dir string) (procTimes, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return procTimes{}, false
	}
	s := string(data)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(f) < 20 {
		return procTimes{}, false
	}
	user, err1 := strconv.ParseUint(f[11], 10, 64)
	system, err2 := strconv.ParseUint(f[12], 10, 64)
	return procTimes{secs: float64(user+system) / procClockTicks, start: f[19], at: time.Now()}, err1 == nil && err2 == nil
}

func readVMThreads(ctx context.Context, dir string, host []HostCore) []vmThread {
	tasks, err := os.ReadDir(filepath.Join(dir, "task"))
	if err != nil {
		return nil
	}
	out := make([]vmThread, 0, len(tasks))
	for _, e := range tasks {
		if ctx.Err() != nil {
			return nil
		}
		tid, err := strconv.ParseInt(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		path := filepath.Join(dir, "task", e.Name())
		name, list := readThreadStatus(filepath.Join(path, "status"))
		role := qemuThreadRole(name)
		if list == "" || role == "" {
			continue
		}
		t := vmThread{tid: int32(tid), role: role, cores: parseCPUList(list)}
		if !slices.ContainsFunc(host, func(c HostCore) bool { return !slices.Contains(t.cores, c.ID) }) {
			t.cores = nil
		}
		if role == RoleVCPU {
			_, _ = fmt.Sscanf(name, "CPU %d/", &t.index)
			if wait, ok := readWait(path); ok {
				t.wait, t.at = wait, time.Now()
			}
		}
		out = append(out, t)
	}
	return out
}

func qemuThreadRole(name string) string {
	switch {
	case vcpuThread.MatchString(name):
		return RoleVCPU
	case strings.HasPrefix(name, "kvm-nx-lpage"):
		return ""
	case strings.HasPrefix(name, "IO ") && name != "IO mon_iothread":
		return RoleIOThread
	}
	return RoleEmulator
}

func readWait(taskDir string) (int64, bool) {
	data, err := os.ReadFile(filepath.Join(taskDir, "schedstat"))
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(data))
	if len(f) < 2 {
		return 0, false
	}
	wait, err := strconv.ParseInt(f[1], 10, 64)
	return wait, err == nil
}

func vmCells(threads []vmThread) []VMCell {
	rank := map[string]int{RoleEmulator: 1, RoleIOThread: 2, RoleVCPU: 3}
	byCore := map[int]*VMCell{}
	for _, t := range threads {
		for _, core := range t.cores {
			c := byCore[core]
			if c == nil {
				c = &VMCell{Core: core, VCPUs: []int{}}
				byCore[core] = c
			}
			if rank[t.role] > rank[c.Role] {
				c.Role = t.role
			}
			if t.role == RoleVCPU {
				c.VCPUs = append(c.VCPUs, t.index)
			}
		}
	}
	cells := make([]VMCell, 0, len(byCore))
	for _, c := range byCore {
		slices.Sort(c.VCPUs)
		cells = append(cells, *c)
	}
	slices.SortFunc(cells, func(a, b VMCell) int { return cmp.Compare(a.Core, b.Core) })
	return cells
}

func measureWait(vm *VM, threads []vmThread, taskDir string) {
	for _, t := range threads {
		if t.at.IsZero() {
			continue
		}
		wait, ok := readWait(filepath.Join(taskDir, strconv.Itoa(int(t.tid))))
		elapsed := float64(time.Since(t.at).Nanoseconds())
		if !ok || elapsed <= 0 {
			continue
		}
		w := min(max(float64(wait-t.wait)/elapsed*100, 0), 100)
		if vm.WaitPercent == nil || w > *vm.WaitPercent {
			vm.WaitPercent, vm.WaitVCPU = &w, t.index
		}
	}
}
