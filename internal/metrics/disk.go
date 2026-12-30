package metrics

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var pseudoFsTypes = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "ramfs": true, "proc": true, "sysfs": true,
	"cgroup": true, "cgroup2": true, "overlay": true, "squashfs": true,
	"mqueue": true, "debugfs": true, "tracefs": true, "securityfs": true,
	"pstore": true, "bpf": true, "configfs": true, "devpts": true, "autofs": true,
	"efivarfs": true, "hugetlbfs": true, "fusectl": true, "binfmt_misc": true,
	"nsfs": true, "rpc_pipefs": true,
}

type HostMount struct {
	Mount  string
	Device string
	FSType string
}

func parseMountinfo(data []byte) []HostMount {
	seenDev := map[string]int{}
	rootMount := map[string]bool{}
	var out []HostMount
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		sep := strings.Index(line, " - ")
		if sep < 0 {
			continue
		}
		left := strings.Fields(line[:sep])
		right := strings.Fields(line[sep+3:])
		if len(left) < 5 || len(right) < 2 {
			continue
		}
		mountPoint := unescapeMount(left[4])
		fsType := right[0]
		device := right[1]
		if pseudoFsTypes[fsType] || !strings.HasPrefix(device, "/dev/") {
			continue
		}
		if isSystemMount(mountPoint) {
			continue
		}
		isRoot := left[3] == "/"
		if idx, ok := seenDev[device]; ok {
			better := isRoot && !rootMount[device] ||
				isRoot == rootMount[device] && len(mountPoint) < len(out[idx].Mount)
			if better {
				out[idx].Mount = mountPoint
				rootMount[device] = isRoot
			}
			continue
		}
		seenDev[device] = len(out)
		rootMount[device] = isRoot
		out = append(out, HostMount{Mount: mountPoint, Device: device, FSType: fsType})
	}
	return out
}

func isSystemMount(mp string) bool {
	for _, p := range []string{"/proc", "/sys", "/dev", "/run", "/host", "/var/lib/docker"} {
		if mp == p || strings.HasPrefix(mp, p+"/") {
			return true
		}
	}
	return false
}

func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			c1, c2, c3 := s[i+1], s[i+2], s[i+3]
			if isOctal(c1) && isOctal(c2) && isOctal(c3) {
				b.WriteByte((c1-'0')<<6 | (c2-'0')<<3 | (c3 - '0'))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

func BaseDisk(device string) string {
	name := strings.TrimPrefix(device, "/dev/")
	if strings.HasPrefix(name, "md") || strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "mapper/") {
		return ""
	}
	if i := strings.LastIndex(name, "p"); i > 0 && isAllDigits(name[i+1:]) && name[i-1] >= '0' && name[i-1] <= '9' {
		return "/dev/" + name[:i]
	}
	if strings.HasPrefix(name, "nvme") {
		return "/dev/" + name
	}
	return "/dev/" + strings.TrimRight(name, "0123456789")
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func ParseSmartctlTemp(out []byte) (float64, bool) {
	var parsed struct {
		Temperature struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return 0, false
	}
	if parsed.Temperature.Current == nil {
		return 0, false
	}
	return *parsed.Temperature.Current, true
}

func DiskTemp(ctx context.Context, device string) (float64, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "smartctl", "-A", "-j", "-n", "standby", device).Output()
	if err != nil && len(out) == 0 {
		return 0, false
	}
	return ParseSmartctlTemp(out)
}

// -n standby never spins up a sleeping disk. The -d sat retry is for Synology's /dev/sataN
// and USB disks, whose attributes smartctl does not read otherwise.
func DiskSmart(ctx context.Context, device string) SmartInfo {
	info := runSmart(ctx, device)
	if info.Temp != nil || info.Standby {
		return info
	}
	if sat := runSmart(ctx, device, "-d", "sat"); sat.Temp != nil || (info.Model == "" && sat.Model != "") {
		return sat
	}
	return info
}

func runSmart(ctx context.Context, device string, extra ...string) SmartInfo {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := append([]string{"-H", "-A", "-i", "-j", "-n", "standby"}, extra...)
	out, _ := exec.CommandContext(ctx, "smartctl", append(args, device)...).Output()
	if len(out) == 0 {
		return SmartInfo{}
	}
	return ParseDiskSmart(out)
}

type SmartInfo struct {
	Temp     *float64
	Model    string
	Health   *bool
	Standby  bool
	Rotation *int
}

var standbyRe = regexp.MustCompile(`(?i)device is in (standby|sleep)`)

func ParseDiskSmart(out []byte) SmartInfo {
	var parsed struct {
		Smartctl struct {
			Messages []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
		ModelName    string `json:"model_name"`
		RotationRate *int   `json:"rotation_rate"`
		SmartStatus  struct {
			Passed *bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current *float64 `json:"current"`
		} `json:"temperature"`
		NVMeLog struct {
			Temperature *float64 `json:"temperature"`
		} `json:"nvme_smart_health_information_log"`
		ATA struct {
			Table []struct {
				ID  int `json:"id"`
				Raw struct {
					Value int64 `json:"value"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
	}
	_ = json.Unmarshal(out, &parsed)

	info := SmartInfo{
		Model:    strings.TrimSpace(parsed.ModelName),
		Health:   parsed.SmartStatus.Passed,
		Rotation: parsed.RotationRate,
	}
	for _, m := range parsed.Smartctl.Messages {
		if standbyRe.MatchString(m.String) {
			info.Standby = true
		}
	}
	if !info.Standby && len(parsed.Smartctl.Messages) == 0 && standbyRe.Match(out) {
		info.Standby = true
	}

	// smartctl reports 0 °C when it could not read the attributes.
	valid := func(v *float64) *float64 {
		if v == nil || *v <= 0 {
			return nil
		}
		return v
	}
	t := valid(parsed.Temperature.Current)
	if t == nil {
		t = valid(parsed.NVMeLog.Temperature)
	}
	if t == nil {
		for _, a := range parsed.ATA.Table {
			if a.ID == 194 || a.ID == 190 {
				v := float64(a.Raw.Value & 0xff)
				if v > 0 && v < 150 {
					t = &v
					break
				}
			}
		}
	}
	info.Temp = t
	return info
}
