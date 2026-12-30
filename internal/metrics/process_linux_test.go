package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func procStatFixture(pid int32, start, user, rss int) []byte {
	fields := strings.Fields("S" + strings.Repeat(" 0", 36))
	fields[11], fields[12] = fmt.Sprint(user), "20"
	fields[19], fields[21], fields[36] = fmt.Sprint(start), fmt.Sprint(rss), "3"
	return []byte(fmt.Sprintf("%d (name with ) brackets) %s\n", pid, strings.Join(fields, " ")))
}

func procStatFamily(pid, ppid int32, start, user, cutime int) []byte {
	fields := strings.Fields("S" + strings.Repeat(" 0", 36))
	fields[1], fields[11], fields[13] = fmt.Sprint(ppid), fmt.Sprint(user), fmt.Sprint(cutime)
	fields[19] = fmt.Sprint(start)
	return []byte(fmt.Sprintf("%d (p%d) %s\n", pid, pid, strings.Join(fields, " ")))
}

func writeProcs(t *testing.T, root string, procs map[int32][]byte) {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, e := range entries {
		require.NoError(t, os.RemoveAll(filepath.Join(root, e.Name())))
	}
	for pid, stat := range procs {
		dir := filepath.Join(root, fmt.Sprint(pid))
		require.NoError(t, os.Mkdir(dir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), stat, 0644))
	}
}

func TestCollectProcessesChildrenCPU(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOST_PROC", root)
	pct := func(ticks float64) float64 { return ticks / procClockTicks * 100 }
	writeProcs(t, root, map[int32][]byte{
		10: procStatFamily(10, 1, 100, 50, 0),
		11: procStatFamily(11, 10, 150, 30, 0),
		14: procStatFamily(14, 10, 160, 5, 0),
		15: procStatFamily(15, 14, 170, 7, 0),
	})
	_, prev, err := CollectProcessesDelta(context.Background(), nil, 0, 0, root, nil)
	require.NoError(t, err)

	writeProcs(t, root, map[int32][]byte{
		10: procStatFamily(10, 1, 100, 50, 109),
		12: procStatFamily(12, 10, 200, 25, 0),
		13: procStatFamily(13, 1, 50, 400, 0),
	})
	rows, _, err := CollectProcessesDelta(context.Background(), prev, time.Second, 10, root, nil)
	require.NoError(t, err)
	byPID := map[int32]Process{}
	for _, r := range rows {
		byPID[r.PID] = r
	}
	require.InDelta(t, pct(67), byPID[10].CPUPercent, 1e-9)
	require.InDelta(t, pct(67), byPID[10].ChildrenCPUPercent, 1e-9)
	require.InDelta(t, pct(25), byPID[12].CPUPercent, 1e-9)
	require.Zero(t, byPID[12].ChildrenCPUPercent)
	require.Zero(t, byPID[13].CPUPercent, "process missed by the last poll must not dump its lifetime")
}

func TestParseProcStat(t *testing.T) {
	p, state, err := parseProcStat(procStatFixture(42, 1234, 80, 10), 42)
	require.NoError(t, err)
	require.Equal(t, "name with ) brackets", p.Name)
	require.Equal(t, uint64(10*os.Getpagesize()), p.MemBytes)
	require.Equal(t, 3, p.LastCPU)
	require.InDelta(t, 100/procClockTicks, state.TotalSecs, 1e-9)
	require.Equal(t, int64(1234), state.CreateMs)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"short", []byte("42 (x) S 0")},
		{"wrong pid", procStatFixture(43, 1, 1, 1)},
		{"invalid counter", []byte(strings.Replace(string(procStatFixture(42, 1, 80, 1)), "80", "bad", 1))},
	} {
		t.Run(tc.name, func(t *testing.T) { _, _, err := parseProcStat(tc.data, 42); require.Error(t, err) })
	}
}

func TestCollectProcessesDeltaLinux(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOST_PROC", root)
	dir := filepath.Join(root, "42")
	require.NoError(t, os.Mkdir(dir, 0755))
	write := func(start, user int, read int) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), procStatFixture(42, start, user, 10), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "io"), []byte(fmt.Sprintf("read_bytes: %d\nwrite_bytes: 200\n", read)), 0644))
	}
	write(1, 80, 100)
	rows, prev, err := CollectProcessesDelta(context.Background(), nil, 0, 0, root, nil)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Len(t, prev, 1)
	write(1, 180, 300)
	rows, _, err = CollectProcessesDelta(context.Background(), prev, time.Second, 1, root, []string{"P", "P", "P", "E"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.InDelta(t, 10000/procClockTicks, rows[0].CPUPercent, 1e-9)
	require.Equal(t, 200.0, *rows[0].ReadBps)
	require.Equal(t, "E", rows[0].CoreType)
	require.Equal(t, []string{"cpu", "ram", "read", "write"}, rows[0].Top)
	write(2, 280, 500)
	rows, _, err = CollectProcessesDelta(context.Background(), prev, time.Second, 1, root, nil)
	require.NoError(t, err)
	require.InDelta(t, 30000/procClockTicks, rows[0].CPUPercent, 1e-9)
	require.Equal(t, 500.0, *rows[0].ReadBps)
	require.NoError(t, os.Remove(filepath.Join(dir, "io")))
	rows, _, err = CollectProcessesDelta(context.Background(), prev, time.Second, 1, root, nil)
	require.NoError(t, err)
	require.Nil(t, rows[0].ReadBps)
	require.NoError(t, os.Remove(filepath.Join(dir, "stat")))
	rows, next, err := CollectProcessesDelta(context.Background(), prev, time.Second, 1, root, nil)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Empty(t, next)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = CollectProcessesDelta(ctx, nil, 0, 0, root, nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestFullProcessName(t *testing.T) {
	for _, tc := range []struct {
		name, comm string
		args       []string
		want       string
	}{
		{"no command line", "qemu-system-x86", nil, "qemu-system-x86"},
		{"truncated name", "qemu-system-x86", []string{"/usr/local/bin/qemu-system-x86_64", "--flag"}, "qemu-system-x86_64"},
		{"path with spaces", "qemu-system-x86", []string{"/opt/my apps/qemu-system-x86_64"}, "qemu-system-x86_64"},
		{"name with spaces", "long process na", []string{"/opt/long process name"}, "long process name"},
		{"renamed process", "custom-title-xx", []string{"/usr/bin/unrelated-command"}, "custom-title-xx"},
		{"short name", "python", []string{"/usr/bin/python3", "script.py"}, "python"},
		{"empty command", "qemu-system-x86", []string{""}, "qemu-system-x86"},
		{"kernel thread", "kworker/0:1", nil, "kworker/0:1"},
	} {
		t.Run(tc.name, func(t *testing.T) { require.Equal(t, tc.want, fullProcessName(tc.comm, tc.args)) })
	}
}

func TestCollectProcessesFullNameFromCmdline(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOST_PROC", root)
	dir := filepath.Join(root, "42")
	require.NoError(t, os.Mkdir(dir, 0755))
	stat := strings.Replace(string(procStatFixture(42, 1, 1, 1)), "name with ) brackets", "qemu-system-x86", 1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cmdline"), []byte("/opt/my apps/qemu-system-x86_64\x00--flag\x00"), 0644))
	rows, _, err := CollectProcessesDelta(context.Background(), nil, time.Second, 1, root, nil)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "qemu-system-x86_64", rows[0].Name)
	require.Equal(t, "/opt/my apps/qemu-system-x86_64 --flag", rows[0].Cmdline)
	require.NoError(t, os.Remove(filepath.Join(dir, "cmdline")))
	rows, _, err = CollectProcessesDelta(context.Background(), nil, time.Second, 1, root, nil)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "qemu-system-x86", rows[0].Name)
	require.Empty(t, rows[0].Cmdline)
}
