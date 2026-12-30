//go:build !linux

package metrics

import (
	"context"
	"time"
)

func CollectProcessesDelta(ctx context.Context, prev map[int32]ProcCPU, elapsed time.Duration, topN int, procPath string, coreTypes []string) ([]Process, map[int32]ProcCPU, error) {
	return collectProcessesPortable(ctx, prev, elapsed, topN, procPath, coreTypes)
}

var procClockTicks = 100.0
