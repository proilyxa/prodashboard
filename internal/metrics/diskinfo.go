package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type DiskInfo struct {
	Removable      bool     `json:"removable"`
	ReadOnly       bool     `json:"read_only"`
	USBSpeedMbps   *float64 `json:"usb_speed_mbps"`
	SessionRead    *uint64  `json:"session_read_bytes"`
	SessionWritten *uint64  `json:"session_written_bytes"`
	FSWritten      *uint64  `json:"fs_written_bytes"`
	FSErrors       *uint64  `json:"fs_errors"`
}

func ReadDiskInfo(sysRoot, device string) (info DiskInfo, ok bool) {
	name := strings.TrimPrefix(device, "/dev/")
	dir := filepath.Join(sysRoot, "block", name)
	if _, err := os.Stat(dir); err != nil {
		return DiskInfo{}, false
	}
	flag := func(f string) bool { return strings.TrimSpace(readSysStr(filepath.Join(dir, f))) == "1" }
	info.Removable, info.ReadOnly = flag("removable"), flag("ro")
	info.USBSpeedMbps = usbSpeed(dir)
	if f := strings.Fields(readSysStr(filepath.Join(dir, "stat"))); len(f) >= 7 {
		r, err1 := strconv.ParseUint(f[2], 10, 64)
		w, err2 := strconv.ParseUint(f[6], 10, 64)
		if err1 == nil && err2 == nil {
			r, w = r*512, w*512
			info.SessionRead, info.SessionWritten = &r, &w
		}
	}
	parts := []string{name}
	if m, err := filepath.Glob(filepath.Join(dir, name+"*", "partition")); err == nil {
		for _, p := range m {
			parts = append(parts, filepath.Base(filepath.Dir(p)))
		}
	}
	add := func(sum **uint64, file string, mul uint64) {
		v, err := strconv.ParseUint(strings.TrimSpace(readSysStr(file)), 10, 64)
		if err != nil {
			return
		}
		if *sum == nil {
			*sum = new(uint64)
		}
		**sum += v * mul
	}
	for _, p := range parts {
		fs := filepath.Join(sysRoot, "fs", "ext4", p)
		add(&info.FSWritten, filepath.Join(fs, "lifetime_write_kbytes"), 1024)
		add(&info.FSErrors, filepath.Join(fs, "errors_count"), 1)
		if n, ok := btrfsErrors(sysRoot, p); ok {
			if info.FSErrors == nil {
				info.FSErrors = new(uint64)
			}
			*info.FSErrors += n
		}
	}
	return info, true
}

func btrfsErrors(sysRoot, part string) (sum uint64, ok bool) {
	m, _ := filepath.Glob(filepath.Join(sysRoot, "fs", "btrfs", "*", "devices", part))
	if len(m) != 1 {
		return 0, false
	}
	fs := filepath.Dir(filepath.Dir(m[0]))
	devs, _ := filepath.Glob(filepath.Join(fs, "devinfo", "*", "error_stats"))
	if len(devs) != 1 {
		return 0, false
	}
	for _, line := range strings.Split(readSysStr(devs[0]), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			if v, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				sum, ok = sum+v, true
			}
		}
	}
	return sum, ok
}

func usbSpeed(blockDir string) *float64 {
	dir, err := filepath.EvalSymlinks(blockDir)
	if err != nil || !strings.Contains(dir, "/usb") {
		return nil
	}
	for ; strings.Contains(dir, "/usb"); dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "idVendor")); err != nil {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(readSysStr(filepath.Join(dir, "speed"))), 64)
		if err != nil || v <= 0 {
			return nil
		}
		return &v
	}
	return nil
}
