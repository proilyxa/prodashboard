package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func mkdisk(t *testing.T, block, name, sectors, vendor, model, rotational string) {
	t.Helper()
	dir := filepath.Join(block, name)
	writeFile(t, filepath.Join(dir, "size"), sectors+"\n")
	writeFile(t, filepath.Join(dir, "device", "vendor"), vendor+"\n")
	writeFile(t, filepath.Join(dir, "device", "model"), model+"\n")
	writeFile(t, filepath.Join(dir, "queue", "rotational"), rotational+"\n")
}

func TestCollectBlockDevices_RaidHierarchy(t *testing.T) {
	sys := t.TempDir()
	block := filepath.Join(sys, "block")

	mkdisk(t, block, "sda", "7814037168", "ATA", "Samsung SSD 870", "0")
	mkdisk(t, block, "sdb", "7814037168", "ATA", "WDC WD40", "1")
	mkdisk(t, block, "sdc", "488397168", "ATA", "KINGSTON", "0")

	writeFile(t, filepath.Join(block, "md0", "size"), "7000000000\n")
	writeFile(t, filepath.Join(block, "md0", "md", "level"), "raid1\n")
	require.NoError(t, os.MkdirAll(filepath.Join(block, "md0", "md", "dev-sda1"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(block, "md0", "md", "dev-sdb1"), 0o755))

	writeFile(t, filepath.Join(block, "loop0", "size"), "100\n")
	writeFile(t, filepath.Join(block, "dm-0", "size"), "100\n")

	devs := CollectBlockDevices(sys, nil)
	byName := map[string]PhysDisk{}
	for _, d := range devs {
		byName[d.Name] = d
	}

	require.Contains(t, byName, "md0")
	require.Equal(t, "raid", byName["md0"].Kind)
	require.Equal(t, "Software RAID (raid1)", byName["md0"].Model)
	var memberNames []string
	for _, m := range byName["md0"].Members {
		memberNames = append(memberNames, m.Name)
		require.NotEmpty(t, m.Model)
	}
	require.ElementsMatch(t, []string{"sda", "sdb"}, memberNames)

	require.Contains(t, byName, "sdc")
	require.NotContains(t, byName, "sda")
	require.NotContains(t, byName, "sdb")
	require.NotContains(t, byName, "loop0")
	require.NotContains(t, byName, "dm-0")
}

func TestCollectBlockDevices_Standalone(t *testing.T) {
	sys := t.TempDir()
	block := filepath.Join(sys, "block")
	mkdisk(t, block, "nvme0n1", "7814037168", "", "Samsung SSD 990", "0")

	devs := CollectBlockDevices(sys, nil)
	require.Len(t, devs, 1)
	require.Equal(t, "ssd", devs[0].Kind)
	require.Equal(t, "Samsung SSD 990", devs[0].Model)
	require.Equal(t, uint64(7814037168)*512, devs[0].SizeBytes)
	require.Empty(t, devs[0].Members)
}

func TestCollectBlockDevices_SynologyLayout(t *testing.T) {
	sys := t.TempDir()
	block := filepath.Join(sys, "block")
	mkdisk(t, block, "sata1", "1953525168", "", "CT1000MX500SSD1", "0")
	mkdisk(t, block, "sata2", "1953525168", "", "WDS100T1R0B", "0")
	part := func(disk, p string) {
		writeFile(t, filepath.Join(block, disk, p, "partition"), "1\n")
		require.NoError(t, os.MkdirAll(filepath.Join(sys, "class", "block"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(block, disk, p), filepath.Join(sys, "class", "block", p)))
	}
	part("sata1", "sata1p1")
	part("sata2", "sata2p1")
	part("sata1", "sata1p3")
	md := func(name string, parts ...string) {
		writeFile(t, filepath.Join(block, name, "md", "level"), "raid1\n")
		for _, p := range parts {
			require.NoError(t, os.MkdirAll(filepath.Join(block, name, "md", "dev-"+p), 0o755))
		}
	}
	md("md0", "sata1p1", "sata2p1")
	md("md3", "sata1p3")

	lun := filepath.Join(sys, "devices", "tcm_loop_0", "tcm_loop_adapter_1", "host6", "block", "iscsi2")
	writeFile(t, filepath.Join(lun, "size"), "2097152\n")
	require.NoError(t, os.Symlink(lun, filepath.Join(block, "iscsi2")))
	mkdisk(t, block, "synoboot", "120166400", "", "SanDisk 3.2Gen1", "1")
	writeFile(t, filepath.Join(block, "synoboot", "removable"), "1\n")

	byName := map[string]PhysDisk{}
	for _, d := range CollectBlockDevices(sys, nil) {
		byName[d.Name] = d
	}
	members := func(md string) (out []string) {
		for _, m := range byName[md].Members {
			out = append(out, m.Name)
			require.Equal(t, "ssd", m.Kind)
		}
		return out
	}
	require.ElementsMatch(t, []string{"sata1", "sata2"}, members("md0"))
	require.ElementsMatch(t, []string{"sata1"}, members("md3"))
	require.NotContains(t, byName, "sata1")
	require.NotContains(t, byName, "iscsi2")
	require.Equal(t, "ssd", byName["synoboot"].Kind)
}

func TestBaseDisk(t *testing.T) {
	for in, want := range map[string]string{
		"/dev/sda1":      "/dev/sda",
		"/dev/sdp1":      "/dev/sdp",
		"/dev/nvme0n1p2": "/dev/nvme0n1",
		"/dev/nvme0n1":   "/dev/nvme0n1",
		"/dev/sata1p1":   "/dev/sata1",
		"/dev/usb1p1":    "/dev/usb1",
		"/dev/mmcblk0p1": "/dev/mmcblk0",
		"/dev/md0":       "",
	} {
		require.Equal(t, want, BaseDisk(in), in)
	}
}
