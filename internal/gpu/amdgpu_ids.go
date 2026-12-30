package gpu

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

const amdgpuIDsPath = "usr/share/libdrm/amdgpu.ids"

var agentRoot = "/"

func AMDProductName(root, dev string) string {
	did := strings.TrimPrefix(strings.TrimSpace(readFileString(filepath.Join(dev, "device"))), "0x")
	rev := strings.TrimPrefix(strings.TrimSpace(readFileString(filepath.Join(dev, "revision"))), "0x")
	if did == "" || rev == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(root, amdgpuIDsPath))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), ",", 3)
		if len(parts) != 3 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(parts[0]), did) && strings.EqualFold(strings.TrimSpace(parts[1]), rev) {
			return strings.TrimSpace(parts[2])
		}
	}
	return ""
}
