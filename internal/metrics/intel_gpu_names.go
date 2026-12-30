package metrics

import (
	_ "embed"
	"strings"
	"sync"
)

//go:embed intel_gpu_ids.txt
var intelGPUIDs string

var intelGPUNames = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(intelGPUIDs, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		if id, name, ok := strings.Cut(line, "\t"); ok {
			m[id] = name
		}
	}
	return m
})

func embeddedPCIName(vendorID, deviceID string) string {
	if strings.ToLower(vendorID) != "8086" {
		return ""
	}
	return intelGPUNames()[strings.ToLower(deviceID)]
}
