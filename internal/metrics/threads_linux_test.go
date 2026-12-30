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

func writeThreadStat(t *testing.T, root string, pid, tid int, name string, ticks, start, cpu int) {
	t.Helper()
	f := strings.Fields("S" + strings.Repeat(" 0", 36))
	f[11], f[19], f[36] = fmt.Sprint(ticks), fmt.Sprint(start), fmt.Sprint(cpu)
	dir := filepath.Join(root, fmt.Sprint(pid), "task", fmt.Sprint(tid))
	require.NoError(t, os.MkdirAll(dir, 0o755))
	tmp := filepath.Join(dir, "tmp")
	require.NoError(t, os.WriteFile(tmp, []byte(fmt.Sprintf("%d (%s) %s\n", tid, name, strings.Join(f, " "))), 0o644))
	require.NoError(t, os.Rename(tmp, filepath.Join(dir, "stat")))
}

func setBootTicks(t *testing.T, now int64) {
	real := bootTicks
	bootTicks = func() (int64, error) { return now, nil }
	t.Cleanup(func() { bootTicks = real })
}

func TestBootTicks(t *testing.T) {
	data, err := os.ReadFile("/proc/self/stat")
	require.NoError(t, err)
	_, self, err := parseProcStat(data, int32(os.Getpid()))
	require.NoError(t, err)
	now, err := bootTicks()
	require.NoError(t, err)
	require.GreaterOrEqual(t, now, self.CreateMs)
	require.Less(t, now-self.CreateMs, int64(300*procClockTicks))
}

func TestSampleThreads(t *testing.T) {
	setBootTicks(t, 900)
	root := t.TempDir()
	writeThreadStat(t, root, 10, 10, "qemu-system-x86", 1000, 5, 16)
	writeThreadStat(t, root, 10, 11, "CPU 0/KVM", 5000, 5, 0)
	writeThreadStat(t, root, 10, 12, "CPU 1/KVM", 9000, 5, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		writeThreadStat(t, root, 10, 11, "CPU 0/KVM", 5040, 5, 0)
		writeThreadStat(t, root, 10, 13, "worker", 20, 900, 1)
	}()
	got, err := SampleThreads(context.Background(), root, 10, 5, 500*time.Millisecond, 3, []string{"P", "E"})
	require.NoError(t, err)
	require.Equal(t, 4, got.Total)
	require.Len(t, got.Threads, 3)
	require.Equal(t, "CPU 0/KVM", got.Threads[0].Name)
	require.Equal(t, "P", got.Threads[0].CoreType)
	require.Equal(t, "worker", got.Threads[1].Name)
	require.InDelta(t, 2, got.Threads[0].CPUPercent/got.Threads[1].CPUPercent, 1e-9)
	require.Zero(t, got.Threads[2].CPUPercent)
}

func TestSampleThreadsGoneAndCancelled(t *testing.T) {
	root := t.TempDir()
	_, err := SampleThreads(context.Background(), root, 10, 0, time.Millisecond, 3, nil)
	require.ErrorIs(t, err, os.ErrNotExist)

	writeThreadStat(t, root, 10, 10, "x", 0, 5, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = SampleThreads(ctx, root, 10, 0, time.Hour, 3, nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestSampleThreadsMissedFirstRead(t *testing.T) {
	setBootTicks(t, 900)
	root := t.TempDir()
	writeThreadStat(t, root, 10, 10, "main", 0, 5, 0)
	go func() {
		time.Sleep(50 * time.Millisecond)
		writeThreadStat(t, root, 10, 12, "old", 60000, 7, 0)
		writeThreadStat(t, root, 10, 13, "last", 60000, 899, 0)
	}()
	got, err := SampleThreads(context.Background(), root, 10, 0, 200*time.Millisecond, 8, nil)
	require.NoError(t, err)
	require.Equal(t, 3, got.Total)
	require.Len(t, got.Threads, 1)
	require.Equal(t, "main", got.Threads[0].Name)
	require.Zero(t, got.Threads[0].CPUPercent)
}

func TestSampleThreadsPIDReused(t *testing.T) {
	root := t.TempDir()
	writeThreadStat(t, root, 10, 10, "new", 0, 99, 0)
	_, err := SampleThreads(context.Background(), root, 10, 5, time.Hour, 8, nil)
	require.ErrorIs(t, err, os.ErrNotExist)
	go func() {
		time.Sleep(50 * time.Millisecond)
		writeThreadStat(t, root, 10, 10, "newer", 0, 200, 0)
	}()
	_, err = SampleThreads(context.Background(), root, 10, 99, 200*time.Millisecond, 8, nil)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestSampleThreadsUnknownProcess(t *testing.T) {
	root := t.TempDir()
	writeThreadStat(t, root, 10, 11, "other", 0, 99, 0)
	_, err := SampleThreads(context.Background(), root, 10, 5, time.Hour, 8, nil)
	require.ErrorIs(t, err, os.ErrNotExist)
}
