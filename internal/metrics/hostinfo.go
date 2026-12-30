package metrics

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func CollectHost(procPath, hostRoot string) *Host {
	h := &Host{}
	h.OS = readOSRelease(filepath.Join(hostRoot, "etc", "os-release"))
	if h.OS == "" {
		h.OS = readSynologyVersion(filepath.Join(hostRoot, "etc.defaults", "VERSION"))
	}
	h.Kernel = strings.TrimSpace(readSysStr(filepath.Join(procPath, "sys", "kernel", "osrelease")))
	h.UptimeSecs = ReadUptime(procPath)
	h.CPUModel, h.CPULogical = readCPUInfo(filepath.Join(procPath, "cpuinfo"))
	if h.OS == "" && h.Kernel == "" && h.CPUModel == "" && h.UptimeSecs == 0 {
		return nil
	}
	return h
}

func ReadUptime(procPath string) uint64 {
	fields := strings.Fields(readSysStr(filepath.Join(procPath, "uptime")))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return uint64(v)
}

func readOSRelease(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var name, pretty string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			pretty = strings.Trim(v, `"`)
		} else if v, ok := strings.CutPrefix(line, "NAME="); ok {
			name = strings.Trim(v, `"`)
		}
	}
	if pretty != "" {
		return pretty
	}
	return name
}

func readSynologyVersion(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	kv := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	ver := kv["productversion"]
	if ver == "" {
		return ""
	}
	name := kv["os_name"]
	if name == "" {
		name = "DSM"
	}
	s := name + " " + ver
	if b := kv["buildnumber"]; b != "" {
		s += "-" + b
	}
	if fix := kv["smallfixnumber"]; fix != "" && fix != "0" {
		s += " Update " + fix
	}
	return s
}

func readCPUInfo(path string) (model string, logical int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "processor":
			logical++
		case "model name", "Model":
			if model == "" {
				model = strings.TrimSpace(val)
			}
		}
	}
	return model, logical
}
