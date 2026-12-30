package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func BackingDevice(sysRoot, device string) string {
	name := strings.TrimPrefix(device, "/dev/")
	dm := ""
	if mapped, ok := strings.CutPrefix(name, "mapper/"); ok {
		dm = dmByName(sysRoot, mapped)
	} else if strings.HasPrefix(name, "dm-") {
		dm = name
	}
	if dm == "" {
		return ""
	}
	for range 16 {
		slaves, err := os.ReadDir(filepath.Join(sysRoot, "block", dm, "slaves"))
		if err != nil || len(slaves) != 1 {
			return ""
		}
		next := slaves[0].Name()
		if !strings.HasPrefix(next, "dm-") {
			return next
		}
		dm = next
	}
	return ""
}

func dmByName(sysRoot, name string) string {
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "block", "dm-*"))
	for _, d := range dirs {
		if strings.TrimSpace(readSysStr(filepath.Join(d, "dm", "name"))) == name {
			return filepath.Base(d)
		}
	}
	return ""
}

func HiddenBlockDevices(procPath, hostRoot string) map[string]bool {
	hidden := map[string]bool{}
	for _, line := range strings.Split(readSysStr(filepath.Join(procPath, "swaps")), "\n")[1:] {
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "/dev/md") {
			hidden[strings.TrimPrefix(f[0], "/dev/")] = true
		}
	}
	if !isSynology(hostRoot) {
		return hidden
	}
	hidden["synoboot"] = true
	if root := rootDevice(procPath); strings.HasPrefix(root, "/dev/md") {
		hidden[strings.TrimPrefix(root, "/dev/")] = true
	}
	return hidden
}

func isSynology(hostRoot string) bool {
	return readSynologyVersion(filepath.Join(hostRoot, "etc.defaults", "VERSION")) != ""
}

func rootDevice(procPath string) string {
	data, err := os.ReadFile(filepath.Join(procPath, "1", "mountinfo"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		left, right := strings.Fields(line[:sep]), strings.Fields(line[sep+3:])
		if len(left) >= 5 && len(right) >= 2 && left[4] == "/" && strings.HasPrefix(right[1], "/dev/") {
			return right[1]
		}
	}
	return ""
}

type VolumeNames struct {
	synology bool
	byDev    map[string]string
}

// DSM fills filesystem labels with creation timestamps.
func ReadVolumeNames(devDir, hostRoot string) VolumeNames {
	v := VolumeNames{synology: isSynology(hostRoot), byDev: map[string]string{}}
	dir := filepath.Join(devDir, "disk", "by-label")
	links, _ := os.ReadDir(dir)
	for _, l := range links {
		target, err := os.Readlink(filepath.Join(dir, l.Name()))
		if err != nil {
			continue
		}
		v.byDev[filepath.Base(target)] = unescapeUdev(l.Name())
	}
	return v
}

func (v VolumeNames) Name(devDir string, d Disk) string {
	if v.synology {
		return d.Mount
	}
	name := strings.TrimPrefix(d.Device, "/dev/")
	if label, ok := v.byDev[name]; ok {
		return label
	}
	if strings.HasPrefix(name, "mapper/") {
		if real, err := filepath.EvalSymlinks(filepath.Join(devDir, name)); err == nil {
			return v.byDev[filepath.Base(real)]
		}
	}
	return ""
}

func unescapeUdev(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
