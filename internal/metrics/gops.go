package metrics

import (
	"context"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

func CollectCPU(ctx context.Context) (*CPU, error) {
	total, err := cpu.PercentWithContext(ctx, 0, false)
	if err != nil {
		return nil, err
	}
	perCore, err := cpu.PercentWithContext(ctx, 0, true)
	if err != nil {
		return nil, err
	}
	c := &CPU{PerCore: perCore}
	if len(total) > 0 {
		c.UsagePercent = total[0]
	}
	return c, nil
}

func CollectMem(ctx context.Context) (*Mem, error) {
	vm, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return nil, err
	}
	m := &Mem{
		TotalBytes:  vm.Total,
		UsedBytes:   vm.Used,
		UsedPercent: vm.UsedPercent,
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		m.SwapTotalBytes = sw.Total
		m.SwapUsedBytes = sw.Used
	}
	return m, nil
}

type NetCounter struct {
	Name    string
	RxBytes uint64
	TxBytes uint64
}

func CollectNetCounters(ctx context.Context) ([]NetCounter, error) {
	stats, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	out := make([]NetCounter, 0, len(stats))
	for _, s := range stats {
		if s.Name == "lo" {
			continue
		}
		out = append(out, NetCounter{Name: s.Name, RxBytes: s.BytesRecv, TxBytes: s.BytesSent})
	}
	return out, nil
}
