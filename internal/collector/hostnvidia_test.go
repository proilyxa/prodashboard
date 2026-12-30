package collector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

func TestFillNVIDIA(t *testing.T) {
	host := func() []gpu.GPU {
		return []gpu.GPU{
			{Name: "Intel iGPU", Source: "host", Key: "host#0000:00:02.0", Driver: "i915"},
			{Name: "NVIDIA GPU", Source: "host", Key: "host#0000:01:00.0", Driver: metrics.NVIDIADriver},
		}
	}
	c := &Collector{}
	gs := host()
	c.fillNVIDIA(gs)
	require.Empty(t, gs[1].Status)

	c.nvPolled = true
	gs = host()
	c.fillNVIDIA(gs)
	require.Empty(t, gs[0].Status)
	require.Equal(t, gpu.StatusNoTool, gs[1].Status)

	w := 30.0
	c.nvCards = map[string]gpu.GPU{"0000:01:00.0": {Name: "NVIDIA GeForce RTX 5090", Vendor: "NVIDIA", Watts: &w}}
	gs = host()
	c.fillNVIDIA(gs)
	require.Empty(t, gs[1].Status)
	require.Equal(t, "NVIDIA GeForce RTX 5090", gs[1].Name)
	require.Equal(t, "host#0000:01:00.0", gs[1].Key)
	require.Equal(t, "host", gs[1].Source)
	require.InDelta(t, 30, *gs[1].Watts, 1e-9)
}

func TestIsLocalAgentNVIDIA(t *testing.T) {
	require.True(t, isLocalAgentNVIDIA(gpu.GPU{Vendor: "NVIDIA", Source: "127.0.0.1:9101"}))
	require.True(t, isLocalAgentNVIDIA(gpu.GPU{Vendor: "NVIDIA", Source: "localhost:9101"}))
	require.False(t, isLocalAgentNVIDIA(gpu.GPU{Vendor: "NVIDIA", Source: "192.168.122.50:9101"}))
	require.False(t, isLocalAgentNVIDIA(gpu.GPU{Vendor: "AMD", Source: "127.0.0.1:9101"}))
}
