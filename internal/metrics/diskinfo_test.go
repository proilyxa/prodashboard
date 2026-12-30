package metrics

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadDiskInfo_FlashDrive(t *testing.T) {
	sys := t.TempDir()
	usb := filepath.Join(sys, "devices", "pci0000:00", "usb2", "2-1")
	writeFile(t, filepath.Join(usb, "idVendor"), "090c\n")
	writeFile(t, filepath.Join(usb, "speed"), "5000\n")
	disk := filepath.Join(usb, "2-1:1.0", "host6", "block", "sdb")
	writeFile(t, filepath.Join(disk, "removable"), "1\n")
	writeFile(t, filepath.Join(disk, "ro"), "0\n")
	writeFile(t, filepath.Join(disk, "stat"), "  100 5 2000 7 50 6 4000 9 0 10 11\n")
	writeFile(t, filepath.Join(disk, "sdb1", "partition"), "1\n")
	writeFile(t, filepath.Join(disk, "sdb2", "partition"), "2\n")
	writeFile(t, filepath.Join(sys, "fs", "ext4", "sdb2", "lifetime_write_kbytes"), "1048576\n")
	writeFile(t, filepath.Join(sys, "fs", "ext4", "sdb2", "errors_count"), "3\n")
	require.NoError(t, os.MkdirAll(filepath.Join(sys, "block"), 0o755))
	require.NoError(t, os.Symlink(disk, filepath.Join(sys, "block", "sdb")))

	i, ok := ReadDiskInfo(sys, "/dev/sdb")
	require.True(t, ok)
	require.True(t, i.Removable)
	require.False(t, i.ReadOnly)
	require.Equal(t, 5000.0, *i.USBSpeedMbps)
	require.Equal(t, uint64(2000*512), *i.SessionRead)
	require.Equal(t, uint64(4000*512), *i.SessionWritten)
	require.Equal(t, uint64(1<<30), *i.FSWritten)
	require.Equal(t, uint64(3), *i.FSErrors)

	disks := CollectBlockDevices(sys, nil)
	require.Len(t, disks, 1)
	require.True(t, disks[0].External)

	t.Setenv("PATH", t.TempDir())
	d, ok := CollectDiskDetail(context.Background(), sys, "/dev/sdb")
	require.True(t, ok)
	require.Nil(t, d.SmartOK)
	require.Equal(t, "usb", d.Bus)
	require.Equal(t, 5000.0, *d.USBSpeedMbps)

	_, ok = CollectDiskDetail(context.Background(), sys, "/dev/sdz")
	require.False(t, ok)
}

func TestReadDiskInfo_SATAWithoutExt4(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "block", "sda", "removable"), "0\n")
	i, ok := ReadDiskInfo(sys, "/dev/sda")
	require.True(t, ok)
	require.Equal(t, DiskInfo{}, i)
}

func TestReadDiskInfo_Btrfs(t *testing.T) {
	sys := t.TempDir()
	writeFile(t, filepath.Join(sys, "block", "sdb", "sdb2", "partition"), "2\n")
	fs := filepath.Join(sys, "fs", "btrfs", "0a1b")
	writeFile(t, filepath.Join(fs, "devices", "sdb2"), "")
	writeFile(t, filepath.Join(fs, "devinfo", "1", "error_stats"),
		"write_errs 2\nread_errs 0\nflush_errs 0\ncorruption_errs 1\ngeneration_errs 0\n")
	i, ok := ReadDiskInfo(sys, "/dev/sdb")
	require.True(t, ok)
	require.Equal(t, uint64(3), *i.FSErrors)
	require.Nil(t, i.FSWritten)

	writeFile(t, filepath.Join(fs, "devinfo", "2", "error_stats"), "write_errs 9\n")
	i, _ = ReadDiskInfo(sys, "/dev/sdb")
	require.Nil(t, i.FSErrors)
}
