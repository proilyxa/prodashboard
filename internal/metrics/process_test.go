package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadLastCPU(t *testing.T) {
	dir := t.TempDir()
	pidDir := filepath.Join(dir, "4321")
	require.NoError(t, os.MkdirAll(pidDir, 0o755))
	fields := "S" + strings.Repeat(" 0", 35) + " 7"
	require.NoError(t, os.WriteFile(filepath.Join(pidDir, "stat"),
		[]byte("4321 (test proc) "+fields+"\n"), 0o644))
	require.Equal(t, 7, readLastCPU(dir, 4321))
	require.Equal(t, -1, readLastCPU(dir, 9999))
}

func TestFormatCPUList(t *testing.T) {
	for _, list := range []string{"", "3", "0-7", "0,2,4", "8-9,12,14-15"} {
		require.Equal(t, list, formatCPUList(parseCPUList(list)))
	}
}

func writeThread(t *testing.T, dir, path, name, list string) {
	t.Helper()
	d := filepath.Join(dir, path)
	require.NoError(t, os.MkdirAll(d, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d, "status"),
		[]byte("Name:\t"+name+"\nCpus_allowed_list:\t"+list+"\n"), 0o644))
}

func TestReadAffinityPinnedVM(t *testing.T) {
	dir := t.TempDir()
	writeThread(t, dir, "300", "qemu-system-x86", "16-19")
	writeThread(t, dir, "300/task/300", "qemu-system-x86", "16-19")
	writeThread(t, dir, "300/task/301", "IO iothread1", "18-19")
	writeThread(t, dir, "300/task/302", "IO mon_iothread", "16-19")
	writeThread(t, dir, "300/task/303", "vhost-300", "16-19")
	for i := range 16 {
		writeThread(t, dir, "300/task/"+strconv.Itoa(310+i), "CPU "+strconv.Itoa(i)+"/KVM", strconv.Itoa(i))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "300/task/399"), 0o755))

	aff, vm := readAffinity(dir, 300, 24)
	require.Equal(t, "0-19", aff)
	want := &VMCores{VCPU: "0-15", OneToOne: true, Emulator: "16-19", IOThread: "18-19", Other: "16-19"}
	require.Equal(t, want, vm)
	aff, _ = readAffinity(dir, 300, 20)
	require.Equal(t, "all", aff)

	writeThread(t, dir, "300/task/304", "kvm-nx-lpage-re", "23")
	aff, vm = readAffinity(dir, 300, 24)
	require.Equal(t, "0-19", aff)
	require.Equal(t, want, vm)
}

func TestReadAffinityIgnoresKernelThread(t *testing.T) {
	dir := t.TempDir()
	writeThread(t, dir, "700/task/700", "qemu-system-x86", "8-15")
	writeThread(t, dir, "700/task/701", "CPU 0/KVM", "8-15")
	writeThread(t, dir, "700/task/702", "kvm-nx-lpage-re", "0-23")
	aff, vm := readAffinity(dir, 700, 24)
	require.Equal(t, "8-15", aff)
	require.Nil(t, vm)
}

func TestReadAffinityNoRoles(t *testing.T) {
	dir := t.TempDir()
	writeThread(t, dir, "400/task/400", "qemu-system-x86", "8-23")
	writeThread(t, dir, "400/task/401", "CPU 0/KVM", "8-23")
	aff, vm := readAffinity(dir, 400, 24)
	require.Equal(t, "8-23", aff)
	require.Nil(t, vm)
	writeThread(t, dir, "500/task/500", "worker", "0-3")
	writeThread(t, dir, "500/task/501", "worker", "8")
	aff, vm = readAffinity(dir, 500, 24)
	require.Equal(t, "0-3,8", aff)
	require.Nil(t, vm)
	writeThread(t, dir, "600/task/600", "qemu-system-x86", "1")
	writeThread(t, dir, "600/task/601", "CPU 0/KVM", "0-1")
	writeThread(t, dir, "600/task/602", "CPU 1/KVM", "0-1")
	_, vm = readAffinity(dir, 600, 24)
	require.Equal(t, &VMCores{VCPU: "0-1", Emulator: "1"}, vm)
}

func TestReadAffinity(t *testing.T) {
	dir := t.TempDir()
	writeThread(t, dir, "100", "x", "8-15")
	writeThread(t, dir, "200", "x", "0-23")
	for pid, want := range map[int32]string{100: "8-15", 200: "all", 999: ""} {
		got, vm := readAffinity(dir, pid, 24)
		require.Equal(t, want, got)
		require.Nil(t, vm)
	}
}

func TestCPUDeltaPercent(t *testing.T) {
	require.InDelta(t, 200.0, cpuDeltaPercent(10, 12, time.Second), 1e-9)
	require.InDelta(t, 50.0, cpuDeltaPercent(10, 10.5, time.Second), 1e-9)
	require.Equal(t, 0.0, cpuDeltaPercent(10, 12, 0))
	require.Equal(t, 0.0, cpuDeltaPercent(12, 10, time.Second))
}

func TestReadProcIO(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "42"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "42", "io"), []byte(
		"rchar: 900\nwchar: 800\nsyscr: 3\nsyscw: 4\nread_bytes: 4096\nwrite_bytes: 8192\ncancelled_write_bytes: 0\n"), 0o644))
	io := readProcIO(dir, 42)
	require.NotNil(t, io)
	require.Equal(t, ProcIO{Read: 4096, Write: 8192}, *io)
	require.Nil(t, readProcIO(dir, 7))
}

func TestIODeltaBps(t *testing.T) {
	require.InDelta(t, 1024.0, ioDeltaBps(0, 2048, 2*time.Second), 1e-9)
	require.Equal(t, 0.0, ioDeltaBps(10, 5, time.Second))
	require.Equal(t, 0.0, ioDeltaBps(0, 5, 0))
}

func TestSelectTop_TopNPerColumn(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	in := []Process{
		{PID: 1, CPUPercent: 50, MemBytes: 10},
		{PID: 2, CPUPercent: 40, MemBytes: 30, WriteBps: f(10)},
		{PID: 3, CPUPercent: 1, MemBytes: 20, ReadBps: f(5), WriteBps: f(0)},
		{PID: 4, CPUPercent: 0, MemBytes: 1, WriteBps: f(1 << 20)},
		{PID: 5, CPUPercent: 0, MemBytes: 2, ReadBps: f(0), WriteBps: f(0)},
	}
	out := selectTop(in, 2)
	top := map[int32][]string{}
	pids := make([]int32, len(out))
	for i, p := range out {
		pids[i] = p.PID
		top[p.PID] = p.Top
	}
	require.Equal(t, []int32{1, 2, 3, 4}, pids)
	require.Equal(t, []string{"cpu", "read"}, top[1])
	require.Equal(t, []string{"cpu", "ram", "write"}, top[2])
	require.Equal(t, []string{"ram", "read"}, top[3])
	require.Equal(t, []string{"write"}, top[4])
	for _, key := range []string{"cpu", "ram", "read", "write"} {
		n := 0
		for _, p := range out {
			for _, k := range p.Top {
				if k == key {
					n++
				}
			}
		}
		require.Equal(t, 2, n, key)
	}
}
