package metrics

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type zpoolInfo struct {
	Name   string
	Size   uint64
	Alloc  uint64
	Free   uint64
	Health string
}

func CollectZpools(ctx context.Context) ([]PhysDisk, []Disk) {
	listOut, err := zpoolCmd(ctx, "list", "-Hp", "-o", "name,size,alloc,free,health")
	if err != nil || len(listOut) == 0 {
		return nil, nil
	}
	var pools []PhysDisk
	var usage []Disk
	for _, p := range parseZpoolList(listOut) {
		pd := PhysDisk{
			Name:      p.Name,
			Device:    p.Name,
			Kind:      "zpool",
			Model:     "ZFS pool (" + strings.ToLower(p.Health) + ")",
			SizeBytes: p.Size,
			Array:     &ArrayState{State: strings.ToUpper(p.Health)},
		}
		statusOut, _ := zpoolCmd(ctx, "status", "-LP", p.Name)
		for _, m := range parseZpoolMembers(statusOut) {
			pd.Members = append(pd.Members, PhysDisk{Name: m, Device: "/dev/" + m})
		}
		pools = append(pools, pd)

		if p.Size > 0 {
			usage = append(usage, Disk{
				Mount:       p.Name,
				Device:      p.Name,
				TotalBytes:  p.Size,
				UsedBytes:   p.Alloc,
				UsedPercent: float64(p.Alloc) / float64(p.Size) * 100,
			})
		}
	}
	return pools, usage
}

func zpoolCmd(ctx context.Context, args ...string) ([]byte, error) {
	return hostCmd(ctx, 5*time.Second, "zpool", args...)
}

// Runs the host's binary through nsenter so that it matches the host's kernel module.
func hostCmd(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	nsargs := append([]string{"-t", "1", "-m", "--", name}, args...)
	if out, err := exec.CommandContext(ctx, "nsenter", nsargs...).Output(); err == nil && len(out) > 0 {
		return out, nil
	}
	return exec.CommandContext(ctx, name, args...).Output()
}

func parseZpoolList(out []byte) []zpoolInfo {
	var pools []zpoolInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		size, _ := strconv.ParseUint(f[1], 10, 64)
		alloc, _ := strconv.ParseUint(f[2], 10, 64)
		free, _ := strconv.ParseUint(f[3], 10, 64)
		pools = append(pools, zpoolInfo{Name: f[0], Size: size, Alloc: alloc, Free: free, Health: f[4]})
	}
	return pools
}

func parseZpoolMembers(out []byte) []string {
	var members []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "/dev/") {
			continue
		}
		base := strings.TrimPrefix(BaseDisk(f[0]), "/dev/")
		if base == "" || seen[base] {
			continue
		}
		seen[base] = true
		members = append(members, base)
	}
	return members
}
