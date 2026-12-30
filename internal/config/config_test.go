package config_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
)

func TestLoad_Defaults(t *testing.T) {
	for _, k := range []string{"ADDR", "SYS_PATH", "HOST_PROC", "HOST_ROOT", "SAMPLE_INTERVAL", "RETENTION", "DB_PATH", "GPU_AGENTS"} {
		t.Setenv(k, "")
	}
	c := config.Load()
	require.Equal(t, ":3011", c.Addr)
	require.Equal(t, "/sys", c.SysPath)
	require.Equal(t, "/proc", c.ProcPath)
	require.Equal(t, "/", c.HostRoot)
	require.Equal(t, 2*time.Second, c.SampleInterval)
	require.Equal(t, 168*time.Hour, c.Retention)
	require.Equal(t, filepath.Join(config.ExeDir(), "metrics.db"), c.DBPath)
	require.Empty(t, c.GPUAgents)
}

func TestLoad_Overrides(t *testing.T) {
	t.Setenv("ADDR", "127.0.0.1:9000")
	t.Setenv("SYS_PATH", "/host/sys")
	t.Setenv("HOST_PROC", "/host/proc")
	t.Setenv("HOST_ROOT", "/host/root")
	t.Setenv("SAMPLE_INTERVAL", "5s")
	t.Setenv("RETENTION", "24h")
	t.Setenv("DB_PATH", "/tmp/m.db")
	t.Setenv("GPU_AGENTS", "http://10.0.0.5:9101, http://10.0.0.6:9101")

	c := config.Load()
	require.Equal(t, "127.0.0.1:9000", c.Addr)
	require.Equal(t, "/host/sys", c.SysPath)
	require.Equal(t, "/host/proc", c.ProcPath)
	require.Equal(t, "/host/root", c.HostRoot)
	require.Equal(t, 5*time.Second, c.SampleInterval)
	require.Equal(t, 24*time.Hour, c.Retention)
	require.Equal(t, "/tmp/m.db", c.DBPath)
	require.Equal(t, []string{"http://10.0.0.5:9101", "http://10.0.0.6:9101"}, c.GPUAgents)
}

func TestLoad_ProcessIntervalDefault(t *testing.T) {
	t.Setenv("PROCESS_INTERVAL", "")
	c := config.Load()
	require.Equal(t, 3*time.Second, c.ProcessInterval)
}

func TestLoad_ProcessIntervalOverride(t *testing.T) {
	t.Setenv("PROCESS_INTERVAL", "10s")
	c := config.Load()
	require.Equal(t, 10*time.Second, c.ProcessInterval)
}

func TestLoad_ProcessCount(t *testing.T) {
	t.Setenv("PROCESS_COUNT", "")
	require.Equal(t, 20, config.Load().ProcessCount)
	t.Setenv("PROCESS_COUNT", "50")
	require.Equal(t, 50, config.Load().ProcessCount)
	t.Setenv("PROCESS_COUNT", "bogus")
	require.Equal(t, 20, config.Load().ProcessCount)
}

func TestLoad_EnergyPrice(t *testing.T) {
	t.Setenv("ENERGY_PRICE", "")
	require.InDelta(t, 0.0, config.Load().EnergyPrice, 1e-9)
	t.Setenv("ENERGY_PRICE", "6.5")
	require.InDelta(t, 6.5, config.Load().EnergyPrice, 1e-9)
	t.Setenv("ENERGY_PRICE", "abc")
	require.InDelta(t, 0.0, config.Load().EnergyPrice, 1e-9)
	t.Setenv("ENERGY_PRICE", "-3")
	require.InDelta(t, 0.0, config.Load().EnergyPrice, 1e-9)
}

func TestLoad_Timezone(t *testing.T) {
	t.Setenv("TZ", "Europe/Moscow")
	require.Equal(t, "Europe/Moscow", config.Load().Timezone)
}
