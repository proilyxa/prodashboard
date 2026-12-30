package metrics

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const DiskKindLVMThin = "lvm-thin"

type lvmThinPool struct {
	VG, LV  string
	Size    uint64
	DataPct float64
}

func CollectLVMThinPools(ctx context.Context, hostRoot string) []Disk {
	out, err := lvmCmd(ctx, "lvs", "--noheadings", "--units", "b", "--nosuffix", "--separator", "|",
		"-o", "vg_name,lv_name,lv_size,data_percent,lv_attr")
	if err != nil || len(out) == 0 {
		return nil
	}
	pools := parseLVSThinPools(out)
	if len(pools) == 0 {
		return nil
	}
	pvOut, _ := lvmCmd(ctx, "pvs", "--noheadings", "--separator", "|", "-o", "pv_name,vg_name")
	pvs := parsePVS(pvOut)
	names := readPVEThinStorages(filepath.Join(hostRoot, "etc", "pve", "storage.cfg"))

	disks := make([]Disk, 0, len(pools))
	for _, p := range pools {
		used := uint64(float64(p.Size) * p.DataPct / 100)
		d := Disk{
			Mount:       p.VG + "/" + p.LV,
			Device:      "/dev/" + p.VG + "/" + p.LV,
			TotalBytes:  p.Size,
			UsedBytes:   used,
			UsedPercent: p.DataPct,
			Kind:        DiskKindLVMThin,
			Volume:      names[p.VG+"/"+p.LV],
		}
		if devs := pvs[p.VG]; len(devs) == 1 {
			d.Backing = strings.TrimPrefix(devs[0], "/dev/")
		}
		disks = append(disks, d)
	}
	return disks
}

func lvmCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	return hostCmd(ctx, 5*time.Second, name, args...)
}

func parseLVSThinPools(out []byte) []lvmThinPool {
	var pools []lvmThinPool
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 5 || !strings.HasPrefix(strings.TrimSpace(f[4]), "t") {
			continue
		}
		size, err := strconv.ParseUint(strings.TrimSpace(f[2]), 10, 64)
		if err != nil || size == 0 {
			continue
		}
		pct, err := strconv.ParseFloat(strings.TrimSpace(f[3]), 64)
		if err != nil {
			continue
		}
		pools = append(pools, lvmThinPool{VG: strings.TrimSpace(f[0]), LV: strings.TrimSpace(f[1]), Size: size, DataPct: pct})
	}
	return pools
}

func parsePVS(out []byte) map[string][]string {
	m := map[string][]string{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 2 || strings.TrimSpace(f[1]) == "" {
			continue
		}
		vg := strings.TrimSpace(f[1])
		m[vg] = append(m[vg], strings.TrimSpace(f[0]))
	}
	return m
}

func readPVEThinStorages(path string) map[string]string {
	names := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return names
	}
	defer f.Close()
	var id, pool, vg string
	flush := func() {
		if id != "" && pool != "" && vg != "" {
			names[vg+"/"+pool] = id
		}
		id, pool, vg = "", "", ""
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			flush()
			if typ, name, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(typ) == "lvmthin" {
				id = strings.TrimSpace(name)
			}
			continue
		}
		if id == "" {
			continue
		}
		key, val, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "thinpool":
			pool = strings.TrimSpace(val)
		case "vgname":
			vg = strings.TrimSpace(val)
		}
	}
	flush()
	return names
}
