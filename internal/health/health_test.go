package health_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/health"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

func ptr[T any](v T) *T { return &v }

func items(h *metrics.Health) map[string]metrics.HealthItem {
	out := map[string]metrics.HealthItem{}
	for _, c := range h.Checks {
		for _, it := range c.Items {
			out[it.ID] = it
		}
	}
	return out
}

func TestEvaluate_NoSourcesNoChecks(t *testing.T) {
	h := health.Evaluate(metrics.Snapshot{}, nil)
	require.Empty(t, h.Checks)
	require.NotNil(t, h.Checks)
}

func TestEvaluate_HealthySystem(t *testing.T) {
	h := health.Evaluate(metrics.Snapshot{
		Temps: &metrics.Temps{CPUCelsius: 70},
		Disks: []metrics.Disk{{Mount: "/", UsedPercent: 89.9}},
		BlockDevices: []metrics.PhysDisk{{Name: "md0", Kind: "raid", Array: &metrics.ArrayState{State: "clean", Disks: 2},
			Members: []metrics.PhysDisk{{Name: "sda", Kind: "hdd", SmartOK: ptr(true), TempCelsius: ptr(40.0)}}}},
		GPUs:      []gpu.GPU{{Key: "host#0", Name: "UHD 770"}},
		GPUAgents: []gpu.AgentStatus{{URL: "http://vm:9101", State: gpu.AgentOnline}},
	}, nil)
	require.Len(t, h.Checks, 7)
	for _, c := range h.Checks {
		require.Equal(t, metrics.HealthOK, c.Status, c.ID)
		require.Empty(t, c.Items, c.ID)
	}
	require.Zero(t, h.Warnings+h.Critical)
}

func TestEvaluate_Problems(t *testing.T) {
	h := health.Evaluate(metrics.Snapshot{
		Temps: &metrics.Temps{CPUCelsius: 96},
		Disks: []metrics.Disk{{Mount: "/data", UsedPercent: 91}, {Mount: "/full", UsedPercent: 97}},
		BlockDevices: []metrics.PhysDisk{
			{Name: "md1", Kind: "raid", Array: &metrics.ArrayState{State: "clean", Disks: 2, Missing: 1},
				Members: []metrics.PhysDisk{{Name: "sdc", Model: "WD", Kind: "hdd", SmartOK: ptr(false), TempCelsius: ptr(55.0)}}},
			{Name: "md2", Kind: "raid", Array: &metrics.ArrayState{State: "active", Disks: 3, Missing: 1, SyncAction: "recover", SyncPercent: ptr(42.0)}},
			{Name: "tank", Kind: "zpool", Array: &metrics.ArrayState{State: "DEGRADED"}},
			{Name: "nvme0n1", Model: "S", Kind: "ssd", TempCelsius: ptr(74.0)},
		},
		GPUs: []gpu.GPU{
			{Key: "host#a", Name: "RTX 5090", Vendor: "NVIDIA", Status: gpu.StatusNoDriver},
			{Key: "host#b", Name: "ASPEED", Vendor: "ASPEED", Status: gpu.StatusLimited, Driver: "ast"},
			{Key: "host#c", Name: "Hidden", Status: gpu.StatusNoDriver, Hidden: true},
		},
		GPUAgents: []gpu.AgentStatus{{URL: "http://a:9101", State: gpu.AgentOffline, Error: "no response"}, {URL: "http://b:9101", State: gpu.AgentConnecting}},
	}, nil)
	got := items(h)
	want := map[string]string{
		"cpu_temp:critical": "critical", "space:/data:warning": "warning", "space:/full:critical": "critical",
		"array:md1:missing1": "critical", "array:md2:rebuild": "warning", "array:tank:degraded": "critical",
		"smart:sdc:WD": "critical", "disk_temp:sdc:WD:warning": "warning",
		"gpu:host#a:no_driver": "warning", "agent:http://a:9101": "warning",
	}
	require.Len(t, got, len(want))
	for id, sev := range want {
		require.Equal(t, sev, got[id].Severity, id)
	}
	require.Contains(t, got["array:md2:rebuild"].Message, "42%")
	require.Equal(t, 5, h.Critical)
	require.Equal(t, 5, h.Warnings)
}

func TestEvaluate_OutdatedAgent(t *testing.T) {
	list := []gpu.AgentStatus{
		{URL: "http://a:9101", State: gpu.AgentOnline, Outdated: true, AgentUpdate: gpu.AgentUpdate{Update: gpu.AgentUpdateReady}},
		{URL: "http://b:9101", State: gpu.AgentOnline, Outdated: true},
		{URL: "http://c:9101", State: gpu.AgentOffline, Outdated: true},
	}
	h := health.Evaluate(metrics.Snapshot{GPUAgents: list}, nil)
	it := h.Checks[0].Items
	require.Len(t, it, 3)
	require.Contains(t, it[0].Message, "new agent version")
	require.Equal(t, "#settings/gpus", it[0].Link)
	require.Contains(t, it[1].Message, "by hand")
	require.Equal(t, "agent:http://c:9101", it[2].ID, "an agent that is off is reported only as offline")

	h = health.Evaluate(metrics.Snapshot{GPUAgents: list[:1]}, []string{"agent:http://a:9101", it[0].ID})
	require.Zero(t, h.Warnings)
	h = health.Evaluate(metrics.Snapshot{GPUAgents: list[:1]}, []string{"agent:http://a:9101", "agent:http://a:9101:outdated1"})
	require.Equal(t, 1, h.Warnings)
}

func TestEvaluate_MutedWarningDoesNotHideCritical(t *testing.T) {
	muted := []string{"space:/data:warning"}
	h := health.Evaluate(metrics.Snapshot{Disks: []metrics.Disk{{Mount: "/data", UsedPercent: 91}}}, muted)
	require.True(t, h.Checks[0].Items[0].Muted)
	require.Equal(t, metrics.HealthOK, h.Checks[0].Status)
	require.Zero(t, h.Warnings)

	h = health.Evaluate(metrics.Snapshot{Disks: []metrics.Disk{{Mount: "/data", UsedPercent: 96}}}, muted)
	require.False(t, h.Checks[0].Items[0].Muted)
	require.Equal(t, 1, h.Critical)
}
