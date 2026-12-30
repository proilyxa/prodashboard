package metrics

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func ReadDRMClientMemory(procPath, sysPath string) map[string]uint64 {
	paths, _ := FindDRMClients(procPath, sysPath)
	mem, _ := SumDRMClientMemory(paths)
	return mem
}

// debugfs shows zero PIDs outside the host PID namespace, so clients are then matched by name.
func FindDRMClients(procPath, sysPath string) (paths []string, cheap bool) {
	pids, ok := drmClientPIDs(procPath, sysPath)
	if !ok {
		pids = nil
		if procs, err := os.ReadDir(procPath); err == nil {
			for _, p := range procs {
				if allDigits(p.Name()) {
					pids = append(pids, p.Name())
				}
			}
		}
	}
	for _, pid := range pids {
		fdDir := filepath.Join(procPath, pid, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err == nil && strings.HasPrefix(target, "/dev/dri/") {
				paths = append(paths, filepath.Join(procPath, pid, "fdinfo", fd.Name()))
			}
		}
	}
	return paths, ok
}

func drmClientPIDs(procPath, sysPath string) ([]string, bool) {
	files, _ := filepath.Glob(filepath.Join(sysPath, "kernel", "debug", "dri", "*", "clients"))
	pids := map[string]bool{}
	names := map[string]bool{}
	read := false
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		read = true
		for i, line := range strings.Split(string(b), "\n") {
			fs := strings.Fields(line)
			if i == 0 || len(fs) < 9 {
				continue
			}
			tail := fs[len(fs)-8:]
			if tgid := tail[0]; tgid != "0" && allDigits(tgid) {
				pids[tgid] = true
			} else {
				names[strings.Join(fs[:len(fs)-8], " ")] = true
			}
		}
	}
	if !read {
		return nil, false
	}
	if len(names) > 0 {
		if procs, err := os.ReadDir(procPath); err == nil {
			for _, p := range procs {
				if !allDigits(p.Name()) || pids[p.Name()] {
					continue
				}
				comm := strings.TrimSpace(readString(filepath.Join(procPath, p.Name(), "comm")))
				if names[comm] {
					pids[p.Name()] = true
				}
			}
		}
	}
	out := make([]string, 0, len(pids))
	for pid := range pids {
		out = append(out, pid)
	}
	return out, true
}

func SumDRMClientMemory(fdinfos []string) (mem map[string]uint64, unknown bool) {
	out := map[string]uint64{}
	seen := map[string]bool{}
	for _, path := range fdinfos {
		pdev, client, resident, ok := parseDRMFdinfo(path)
		if !ok {
			if _, err := os.Stat(path); err == nil {
				unknown = true
			}
			continue
		}
		if seen[pdev+"/"+client] {
			continue
		}
		seen[pdev+"/"+client] = true
		out[pdev] += resident
	}
	return out, unknown
}

func parseDRMFdinfo(path string) (pdev, client string, resident uint64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", 0, false
	}
	defer f.Close()
	var legacy uint64
	hasMem, hasLegacy := false, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, val, found := strings.Cut(sc.Text(), ":")
		if !found {
			continue
		}
		val = strings.TrimSpace(val)
		switch {
		case key == "drm-pdev":
			pdev = val
		case key == "drm-client-id":
			client = val
		case strings.HasPrefix(key, "drm-resident-"):
			if b, ok := parseDRMSize(val); ok {
				resident += b
				hasMem = true
			}
		case strings.HasPrefix(key, "drm-memory-"):
			if b, ok := parseDRMSize(val); ok {
				legacy += b
				hasLegacy = true
			}
		}
	}
	if !hasMem && hasLegacy {
		resident, hasMem = legacy, true
	}
	return pdev, client, resident, pdev != "" && client != "" && hasMem
}

func parseDRMSize(s string) (uint64, bool) {
	num, unit, _ := strings.Cut(s, " ")
	v, err := strconv.ParseUint(num, 10, 64)
	if err != nil {
		return 0, false
	}
	switch strings.TrimSpace(unit) {
	case "":
		return v, true
	case "KiB":
		return v << 10, true
	case "MiB":
		return v << 20, true
	case "GiB":
		return v << 30, true
	}
	return 0, false
}
