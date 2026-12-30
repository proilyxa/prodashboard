package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func fakeDRMFd(t *testing.T, proc string, pid, fd int, target, fdinfo string) {
	t.Helper()
	dir := filepath.Join(proc, strconv.Itoa(pid))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "fd"), 0o755))
	require.NoError(t, os.Symlink(target, filepath.Join(dir, "fd", strconv.Itoa(fd))))
	writeFile(t, filepath.Join(dir, "fdinfo", strconv.Itoa(fd)), fdinfo)
}

func TestReadDRMClientMemory(t *testing.T) {
	proc := t.TempDir()
	vm := "pos:\t0\ndrm-driver:\ti915\ndrm-pdev:\t0000:00:02.0\ndrm-client-id:\t475\n" +
		"drm-total-system0:\t395384 KiB\ndrm-resident-system0:\t268932 KiB\ndrm-total-stolen-local0:\t0\n" +
		"drm-resident-stolen-local0:\t0\n"
	fakeDRMFd(t, proc, 100, 3, "/dev/dri/renderD128", vm)
	fakeDRMFd(t, proc, 100, 9, "/dev/dri/renderD128", vm)
	fakeDRMFd(t, proc, 100, 10, "/dev/dri/renderD128", vm)
	fakeDRMFd(t, proc, 200, 25, "/dev/dri/renderD128",
		"drm-pdev:\t0000:00:02.0\ndrm-client-id:\t679\ndrm-total-system0:\t3 MiB\ndrm-resident-system0:\t2 MiB\n")
	fakeDRMFd(t, proc, 300, 4, "/dev/dri/card1",
		"drm-pdev:\t0000:03:00.0\ndrm-client-id:\t1\ndrm-memory-vram:\t4096\ndrm-memory-gtt:\t1 KiB\n")
	fakeDRMFd(t, proc, 300, 5, "/tmp/file", "drm-pdev:\t0000:00:02.0\ndrm-client-id:\t9\ndrm-resident-system0:\t1 GiB\n")
	fakeDRMFd(t, proc, 300, 6, "/dev/dri/card0", "drm-pdev:\t0000:00:02.0\ndrm-client-id:\t10\n")
	require.NoError(t, os.MkdirAll(filepath.Join(proc, "self"), 0o755))

	got := ReadDRMClientMemory(proc, t.TempDir())
	require.Equal(t, map[string]uint64{
		"0000:00:02.0": 268932<<10 + 2<<20,
		"0000:03:00.0": 4096 + 1<<10,
	}, got)
}

func TestParseDRMSize(t *testing.T) {
	for in, want := range map[string]uint64{"4096": 4096, "3 KiB": 3 << 10, "5 MiB": 5 << 20, "1 GiB": 1 << 30} {
		v, ok := parseDRMSize(in)
		require.True(t, ok, in)
		require.Equal(t, want, v, in)
	}
	_, ok := parseDRMSize("3 TB")
	require.False(t, ok)
}

func TestFindDRMClients_FromDebugfs(t *testing.T) {
	proc, sys := t.TempDir(), t.TempDir()
	info := "drm-pdev:\t0000:00:02.0\ndrm-client-id:\t1\ndrm-resident-system0:\t1 MiB\n"
	fakeDRMFd(t, proc, 100, 3, "/dev/dri/renderD128", info)
	fakeDRMFd(t, proc, 200, 4, "/dev/dri/renderD128", strings.Replace(info, "\t1\n", "\t2\n", 1))
	fakeDRMFd(t, proc, 300, 5, "/dev/dri/renderD128", info)
	writeFile(t, filepath.Join(proc, "100", "comm"), "qemu-system-x86\n")
	writeFile(t, filepath.Join(proc, "300", "comm"), "other\n")
	writeFile(t, filepath.Join(sys, "kernel", "debug", "dri", "0", "clients"),
		"             command  tgid dev master a   uid      magic                                                             name                   id\n"+
			"     qemu-system-x86     0 128   n    n 64055          0                                                          <unset>                  475\n"+
			"             selkies   200 128   n    n  1001          0                                                          <unset>                  679\n")

	paths, cheap := FindDRMClients(proc, sys)
	require.True(t, cheap)
	require.ElementsMatch(t, []string{
		filepath.Join(proc, "100", "fdinfo", "3"),
		filepath.Join(proc, "200", "fdinfo", "4"),
	}, paths)
}

func TestSumDRMClientMemory_OldKernelIsUnknown(t *testing.T) {
	proc := t.TempDir()
	fakeDRMFd(t, proc, 100, 3, "/dev/dri/renderD128", "pos:\t0\nflags:\t02100002\nmnt_id:\t25\n")
	paths, _ := FindDRMClients(proc, t.TempDir())
	mem, unknown := SumDRMClientMemory(paths)
	require.Empty(t, mem)
	require.True(t, unknown)

	_, unknown = SumDRMClientMemory(nil)
	require.False(t, unknown)
}
