//go:build !windows

package metrics

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// A disk mounted after the container started is not visible inside it: the folder there still
// belongs to the parent file system, whose size would be shown for the disk.
func mountedLater(hostRoot, mount string) bool {
	if mount == "/" {
		return false
	}
	var at, above unix.Stat_t
	path := filepath.Join(hostRoot, mount)
	return unix.Stat(path, &at) == nil && unix.Stat(filepath.Dir(path), &above) == nil && at.Dev == above.Dev
}

func CollectDiskUsage(procRoot, hostRoot string) ([]Disk, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, "1", "mountinfo"))
	if err != nil {
		data, err = os.ReadFile(filepath.Join(procRoot, "self", "mountinfo"))
		if err != nil {
			return nil, err
		}
	}
	mounts := parseMountinfo(data)
	out := make([]Disk, 0, len(mounts))
	for _, m := range mounts {
		if hostRoot != "/" && mountedLater(hostRoot, m.Mount) {
			continue
		}
		var st unix.Statfs_t
		if err := unix.Statfs(filepath.Join(hostRoot, m.Mount), &st); err != nil {
			continue
		}
		bs := uint64(st.Bsize)
		total := st.Blocks * bs
		if total < 1<<30 {
			continue
		}
		avail := st.Bavail * bs
		used := (st.Blocks - st.Bfree) * bs
		var pct float64
		if used+avail > 0 {
			pct = float64(used) / float64(used+avail) * 100
		}
		out = append(out, Disk{
			Mount:       m.Mount,
			Device:      m.Device,
			TotalBytes:  total,
			UsedBytes:   used,
			UsedPercent: pct,
		})
	}
	return out, nil
}
