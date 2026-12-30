package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type PhysDisk struct {
	Name        string      `json:"name"`
	Device      string      `json:"device"`
	Model       string      `json:"model"`
	SizeBytes   uint64      `json:"size_bytes"`
	Kind        string      `json:"kind"`
	TempCelsius *float64    `json:"temp_celsius"`
	SmartOK     *bool       `json:"smart_ok"`
	Members     []PhysDisk  `json:"members,omitempty"`
	Standby     bool        `json:"standby,omitempty"`
	External    bool        `json:"external,omitempty"`
	Array       *ArrayState `json:"array,omitempty"`
}

func CollectBlockDevices(sysRoot string, hidden map[string]bool) []PhysDisk {
	base := filepath.Join(sysRoot, "block")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}

	disks := map[string]PhysDisk{}
	var diskOrder, mdNames []string
	for _, e := range entries {
		name := e.Name()
		if hidden[name] {
			continue
		}
		if strings.HasPrefix(name, "md") {
			mdNames = append(mdNames, name)
			continue
		}
		if skipBlockDev(name) || isVirtualDisk(base, name) {
			continue
		}
		disks[name] = readDisk(base, name)
		diskOrder = append(diskOrder, name)
	}

	memberOf := map[string]bool{}
	var out []PhysDisk
	for _, md := range mdNames {
		dir := filepath.Join(base, md)
		r := PhysDisk{Name: md, Device: "/dev/" + md, Kind: "raid"}
		if sectors := readSysUint(filepath.Join(dir, "size")); sectors > 0 {
			r.SizeBytes = sectors * 512
		}
		if level := strings.TrimSpace(readSysStr(filepath.Join(dir, "md", "level"))); level != "" {
			r.Model = "Software RAID (" + level + ")"
		} else {
			r.Model = "Software RAID"
		}
		r.Members = raidMembers(sysRoot, md, disks, memberOf)
		r.Array = mdState(filepath.Join(dir, "md"))
		out = append(out, r)
	}
	for _, name := range diskOrder {
		if memberOf[name] {
			continue
		}
		out = append(out, disks[name])
	}
	return out
}

func mdState(dir string) *ArrayState {
	state := strings.TrimSpace(readSysStr(filepath.Join(dir, "array_state")))
	if state == "" {
		return nil
	}
	a := &ArrayState{State: state, Disks: int(readSysUint(filepath.Join(dir, "raid_disks"))),
		Missing: int(readSysUint(filepath.Join(dir, "degraded")))}
	if act := strings.TrimSpace(readSysStr(filepath.Join(dir, "sync_action"))); act != "idle" && act != "frozen" {
		a.SyncAction = act
	}
	if done, total, ok := strings.Cut(readSysStr(filepath.Join(dir, "sync_completed")), "/"); ok {
		d, err1 := strconv.ParseFloat(strings.TrimSpace(done), 64)
		t, err2 := strconv.ParseFloat(strings.TrimSpace(total), 64)
		if err1 == nil && err2 == nil && t > 0 {
			p := d / t * 100
			a.SyncPercent = &p
		}
	}
	return a
}

func readDisk(base, name string) PhysDisk {
	dir := filepath.Join(base, name)
	d := PhysDisk{Name: name, Device: "/dev/" + name}
	if sectors := readSysUint(filepath.Join(dir, "size")); sectors > 0 {
		d.SizeBytes = sectors * 512
	}
	vendor := strings.TrimSpace(readSysStr(filepath.Join(dir, "device", "vendor")))
	model := strings.TrimSpace(readSysStr(filepath.Join(dir, "device", "model")))
	d.Model = strings.TrimSpace(vendor + " " + model)
	if d.Model == "" {
		d.Model = name
	}
	switch strings.TrimSpace(readSysStr(filepath.Join(dir, "queue", "rotational"))) {
	case "0":
		d.Kind = "ssd"
	case "1":
		d.Kind = "hdd"
	default:
		d.Kind = "disk"
	}
	removable := strings.TrimSpace(readSysStr(filepath.Join(dir, "removable"))) == "1"
	d.External = removable || DetectBus(filepath.Dir(base), d.Device) == "usb"
	if d.Kind == "hdd" && removable {
		// USB bridges report rotational=1 for flash drives.
		d.Kind = "ssd"
	}
	return d
}

func isVirtualDisk(base, name string) bool {
	target, err := filepath.EvalSymlinks(filepath.Join(base, name))
	if err != nil {
		return false
	}
	return strings.Contains(target, "/devices/virtual/") || strings.Contains(target, "/tcm_loop")
}

func partitionDisk(sysRoot, part string) string {
	link := filepath.Join(sysRoot, "class", "block", part)
	if target, err := filepath.EvalSymlinks(link); err == nil {
		if _, err := os.Stat(filepath.Join(target, "partition")); err == nil {
			return filepath.Base(filepath.Dir(target))
		}
		return part
	}
	return strings.TrimPrefix(BaseDisk("/dev/"+part), "/dev/")
}

func raidMembers(sysRoot, md string, disks map[string]PhysDisk, memberOf map[string]bool) []PhysDisk {
	entries, err := os.ReadDir(filepath.Join(sysRoot, "block", md, "md"))
	if err != nil {
		return nil
	}
	var members []PhysDisk
	seen := map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "dev-") {
			continue
		}
		part := strings.TrimPrefix(n, "dev-")
		whole := part
		if _, isDisk := disks[part]; !isDisk {
			whole = partitionDisk(sysRoot, part)
		}
		if whole == "" || seen[whole] {
			continue
		}
		seen[whole] = true
		memberOf[whole] = true
		if d, ok := disks[whole]; ok {
			members = append(members, d)
		} else {
			members = append(members, PhysDisk{Name: whole, Device: "/dev/" + whole})
		}
	}
	return members
}

func skipBlockDev(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "sr", "fd", "dm-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func readSysStr(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func readSysUint(path string) uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(readSysStr(path)), 10, 64)
	if err != nil {
		return 0
	}
	return v
}
