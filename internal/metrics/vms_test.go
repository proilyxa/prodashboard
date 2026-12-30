package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeProc struct {
	t   *testing.T
	dir string
}

func (p fakeProc) write(path, data string) {
	p.t.Helper()
	full := filepath.Join(p.dir, path)
	require.NoError(p.t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(p.t, os.WriteFile(full+".tmp", []byte(data), 0o644))
	require.NoError(p.t, os.Rename(full+".tmp", full))
}

func (p fakeProc) process(pid int, comm string, args ...string) {
	p.write(fmt.Sprintf("%d/comm", pid), comm+"\n")
	cmdline := ""
	if len(args) > 0 {
		cmdline = strings.Join(args, "\x00") + "\x00"
	}
	p.write(fmt.Sprintf("%d/cmdline", pid), cmdline)
	p.stat(pid, 0, 7)
}

func (p fakeProc) stat(pid, ticks, start int) {
	f := strings.Fields("S" + strings.Repeat(" 0", 36))
	f[11], f[19] = strconv.Itoa(ticks), strconv.Itoa(start)
	p.write(fmt.Sprintf("%d/stat", pid), fmt.Sprintf("%d (x) y) %s\n", pid, strings.Join(f, " ")))
}

func hostCores(types ...string) []HostCore {
	out := make([]HostCore, len(types))
	for i, t := range types {
		out[i] = HostCore{ID: i, Type: t}
	}
	return out
}

func (p fakeProc) thread(pid, tid int, name, cores string, wait time.Duration) {
	writeThread(p.t, p.dir, fmt.Sprintf("%d/task/%d", pid, tid), name, cores)
	p.schedstat(pid, tid, wait)
}

func (p fakeProc) schedstat(pid, tid int, wait time.Duration) {
	p.write(fmt.Sprintf("%d/task/%d/schedstat", pid, tid), fmt.Sprintf("1 %d 5\n", wait))
}

func TestSampleVMs(t *testing.T) {
	p := fakeProc{t, t.TempDir()}
	p.process(100, "qemu-system-x86", "/usr/bin/qemu-system-x86_64", "-name", "guest=Game,debug-threads=on")
	for i := range 4 {
		p.thread(100, 110+i, "CPU "+strconv.Itoa(i)+"/KVM", strconv.Itoa(i), time.Second)
	}
	p.thread(100, 100, "qemu-system-x86", "4-5", 0)
	p.thread(100, 120, "IO iothread1", "5", 0)
	p.thread(100, 121, "kvm-nx-lpage-re", "7", 0)
	p.process(200, "kvm", "/usr/bin/kvm", "-name", "Work,debug-threads=on")
	p.thread(200, 200, "kvm", "2-6", 0)
	p.thread(200, 201, "CPU 0/KVM", "2-6", 0)
	p.process(50, "qemu-system-x86", "qemu-system-x86_64", "-name", "guest=Free")
	p.thread(50, 50, "qemu-system-x86", "0-7", 0)
	p.thread(50, 51, "CPU 0/KVM", "0-7", 0)
	p.process(60, "kvm")
	p.thread(60, 60, "kvm", "0-7", 0)
	p.process(61, "bash", "bash")
	p.process(62, "qemu-nbd", "qemu-nbd")

	go func() {
		time.Sleep(50 * time.Millisecond)
		p.stat(100, 20, 7)
		p.schedstat(100, 112, time.Second+100*time.Millisecond)
	}()
	types := hostCores("P", "P", "P", "P", "E", "E", "E", "E")
	r, err := SampleVMs(context.Background(), p.dir, 400*time.Millisecond, types)
	require.NoError(t, err)
	require.Equal(t, types, r.Cores)
	require.Len(t, r.VMs, 3)

	game, work, free := r.VMs[0], r.VMs[1], r.VMs[2]
	require.Equal(t, "Game", game.Name)
	require.Equal(t, 4, game.VCPUs)
	require.Equal(t, []VMCell{
		{Core: 0, Role: RoleVCPU, VCPUs: []int{0}},
		{Core: 1, Role: RoleVCPU, VCPUs: []int{1}},
		{Core: 2, Role: RoleVCPU, VCPUs: []int{2}},
		{Core: 3, Role: RoleVCPU, VCPUs: []int{3}},
		{Core: 4, Role: RoleEmulator, VCPUs: []int{}},
		{Core: 5, Role: RoleIOThread, VCPUs: []int{}},
	}, game.Cells)
	require.NotNil(t, game.CPUPercent)
	require.NotNil(t, game.WaitPercent)
	require.Equal(t, 2, game.WaitVCPU)
	require.InDelta(t, 2, *game.CPUPercent / *game.WaitPercent, 0.2)
	require.InDelta(t, 25, *game.WaitPercent, 8)

	require.Equal(t, "Work", work.Name)
	require.Len(t, work.Cells, 5)
	require.Equal(t, "Free", free.Name)
	require.Empty(t, free.Cells)
	require.Zero(t, *free.WaitPercent)
}

func TestSampleVMsEdges(t *testing.T) {
	p := fakeProc{t, t.TempDir()}
	start := time.Now()
	r, err := SampleVMs(context.Background(), p.dir, time.Hour, nil)
	require.NoError(t, err)
	require.Less(t, time.Since(start), time.Second)
	require.Equal(t, []VM{}, r.VMs)

	p.process(7, "qemu:web", "qemu-system-x86_64")
	writeThread(t, p.dir, "7/task/7", "qemu-system-x86", "1")
	r, err = SampleVMs(context.Background(), p.dir, time.Millisecond, hostCores("", ""))
	require.NoError(t, err)
	zero := 0.0
	require.Equal(t, []VM{{PID: 7, Name: "VM 7", CPUPercent: &zero, Cells: []VMCell{{Core: 1, Role: RoleEmulator, VCPUs: []int{}}}}}, r.VMs)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = SampleVMs(ctx, p.dir, time.Hour, hostCores("", ""))
	require.ErrorIs(t, err, context.Canceled)
}

func TestQEMUGuestName(t *testing.T) {
	for arg, want := range map[string]string{
		"guest=WIN 11 Easy,debug-threads=on": "WIN 11 Easy",
		"web,debug-threads=on":               "web",
		"guest=a,,b,process=x":               "a,b",
		"plain":                              "plain",
	} {
		require.Equal(t, want, qemuGuestName([]byte("qemu\x00-name\x00"+arg+"\x00-m\x001G\x00")))
	}
	require.Empty(t, qemuGuestName([]byte("qemu\x00-m\x001G\x00")))
	require.Empty(t, qemuGuestName([]byte("qemu\x00-name")))
}

func TestSampleVMsGone(t *testing.T) {
	p := fakeProc{t, t.TempDir()}
	p.process(7, "kvm", "/usr/bin/kvm", "-name", "web")
	p.thread(7, 7, "kvm", "1", 0)
	go func() {
		time.Sleep(50 * time.Millisecond)
		p.stat(7, 0, 900)
	}()
	r, err := SampleVMs(context.Background(), p.dir, 200*time.Millisecond, hostCores("", ""))
	require.NoError(t, err)
	require.Equal(t, []VM{}, r.VMs)
}

func TestVMCellsPartialMasks(t *testing.T) {
	cells := vmCells([]vmThread{
		{role: RoleVCPU, index: 0, cores: []int{0, 1}},
		{role: RoleVCPU, index: 1, cores: []int{1, 2}},
		{role: RoleVCPU, index: 2, cores: []int{2}},
	})
	require.Equal(t, []VMCell{
		{Core: 0, Role: RoleVCPU, VCPUs: []int{0}},
		{Core: 1, Role: RoleVCPU, VCPUs: []int{0, 1}},
		{Core: 2, Role: RoleVCPU, VCPUs: []int{1, 2}},
	}, cells)
}

func TestVMsSparseCores(t *testing.T) {
	sys := t.TempDir()
	cpu := filepath.Join(sys, "devices", "system", "cpu")
	require.NoError(t, os.MkdirAll(cpu, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(cpu, "online"), []byte("0-1,12-13\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(sys, "devices", "cpu_atom"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sys, "devices", "cpu_atom", "cpus"), []byte("12-13\n"), 0o644))
	cores := HostCores(sys)
	require.Equal(t, []HostCore{{0, ""}, {1, ""}, {12, "E"}, {13, "E"}}, cores)
	require.Nil(t, HostCores(t.TempDir()))

	p := fakeProc{t, t.TempDir()}
	p.process(7, "kvm", "/usr/bin/kvm", "-name", "web")
	p.thread(7, 7, "kvm", "0-1,12-13", 0)
	p.thread(7, 8, "CPU 0/KVM", "13", 0)
	r, err := SampleVMs(context.Background(), p.dir, time.Millisecond, cores)
	require.NoError(t, err)
	require.Equal(t, []VMCell{{Core: 13, Role: RoleVCPU, VCPUs: []int{0}}}, r.VMs[0].Cells)
}
