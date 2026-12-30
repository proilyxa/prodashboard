package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func fakeDM(t *testing.T, sys, dm, name string, slaves ...string) {
	t.Helper()
	writeFile(t, filepath.Join(sys, "block", dm, "dm", "name"), name+"\n")
	for _, s := range slaves {
		require.NoError(t, os.MkdirAll(filepath.Join(sys, "block", dm, "slaves", s), 0o755))
	}
}

func TestBackingDevice_SynologyVolume(t *testing.T) {
	sys := t.TempDir()
	fakeDM(t, sys, "dm-3", "vg1-volume_1", "md2")
	fakeDM(t, sys, "dm-5", "cachedev_1", "dm-3")
	fakeDM(t, sys, "dm-7", "vg-spanned", "md3", "md4")

	require.Equal(t, "md2", BackingDevice(sys, "/dev/mapper/cachedev_1"))
	require.Equal(t, "md2", BackingDevice(sys, "/dev/dm-5"))
	require.Equal(t, "", BackingDevice(sys, "/dev/mapper/vg-spanned"))
	require.Equal(t, "", BackingDevice(sys, "/dev/sda1"))
	require.Equal(t, "", BackingDevice(sys, "/dev/mapper/nope"))
}

func TestHiddenBlockDevices(t *testing.T) {
	proc, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(proc, "swaps"),
		"Filename\tType\tSize\tUsed\tPriority\n/dev/md1                                partition\t2096124\t990424\t-2\n")
	writeFile(t, filepath.Join(proc, "1", "mountinfo"),
		"21 1 9:0 / / rw,noatime - ext4 /dev/md0 rw\n30 21 253:5 /@syno /volume1 rw - btrfs /dev/mapper/cachedev_1 rw\n")

	require.Equal(t, map[string]bool{"md1": true}, HiddenBlockDevices(proc, root))

	writeFile(t, filepath.Join(root, "etc.defaults", "VERSION"), "productversion=\"7.4.1\"\nbuildnumber=\"90080\"\n")
	require.Equal(t, map[string]bool{"md0": true, "md1": true, "synoboot": true}, HiddenBlockDevices(proc, root))
}

func TestCollectBlockDevices_HiddenArrayKeepsItsDisks(t *testing.T) {
	sys := t.TempDir()
	block := filepath.Join(sys, "block")
	mkdisk(t, block, "sata1", "1953525168", "", "CT1000MX500SSD1", "0")
	mkdisk(t, block, "sata3", "1953525168", "", "New disk", "0")
	mkdisk(t, block, "synoboot", "120166400", "", "SanDisk", "1")
	for _, md := range []string{"md0", "md2"} {
		writeFile(t, filepath.Join(block, md, "md", "level"), "raid1\n")
	}
	for _, m := range []string{"md0/md/dev-sata1", "md0/md/dev-sata3", "md2/md/dev-sata1"} {
		require.NoError(t, os.MkdirAll(filepath.Join(block, m), 0o755))
	}

	var names []string
	for _, d := range CollectBlockDevices(sys, map[string]bool{"md0": true, "synoboot": true}) {
		names = append(names, d.Name)
	}
	require.ElementsMatch(t, []string{"md2", "sata3"}, names)
}

func TestReadVolumeNames(t *testing.T) {
	dev, host := t.TempDir(), t.TempDir()
	byLabel := filepath.Join(dev, "disk", "by-label")
	require.NoError(t, os.MkdirAll(byLabel, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dev, "mapper"), 0o755))
	require.NoError(t, os.Symlink("../../md0", filepath.Join(byLabel, "data")))
	require.NoError(t, os.Symlink("../../md1", filepath.Join(byLabel, `my\x20media`)))
	require.NoError(t, os.Symlink("../../dm-3", filepath.Join(byLabel, "lvdata")))
	writeFile(t, filepath.Join(dev, "dm-3"), "")
	require.NoError(t, os.Symlink("../dm-3", filepath.Join(dev, "mapper", "vg-lv")))

	v := ReadVolumeNames(dev, host)

	require.Equal(t, "data", v.Name(dev, Disk{Device: "/dev/md0", Mount: "/srv/dev-disk-by-uuid-0b7c"}))
	require.Equal(t, "my media", v.Name(dev, Disk{Device: "/dev/md1"}))
	require.Equal(t, "lvdata", v.Name(dev, Disk{Device: "/dev/mapper/vg-lv"}))
	require.Equal(t, "", v.Name(dev, Disk{Device: "/dev/md2", Mount: "/srv/x"}))
}

func TestReadVolumeNames_SynologyUsesVolumeMount(t *testing.T) {
	dev, host := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(host, "etc.defaults", "VERSION"), "os_name=\"DSM\"\nproductversion=\"7.4.1\"\n")
	byLabel := filepath.Join(dev, "disk", "by-label")
	require.NoError(t, os.MkdirAll(byLabel, 0o755))
	require.NoError(t, os.Symlink("../../dm-5", filepath.Join(byLabel, "2023.05.17-11:23:45 v64570")))

	v := ReadVolumeNames(dev, host)

	require.Equal(t, "/volume1", v.Name(dev, Disk{Device: "/dev/mapper/cachedev_1", Mount: "/volume1"}))
}
