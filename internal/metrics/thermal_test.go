package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMilliCelsius(t *testing.T) {
	v, err := parseMilliCelsius("45000\n")
	require.NoError(t, err)
	require.InDelta(t, 45.0, v, 1e-9)

	_, err = parseMilliCelsius("x")
	require.Error(t, err)
}

func writeHwmon(t *testing.T, sys, hwmon, name string, temps map[string]string) {
	t.Helper()
	dir := filepath.Join(sys, "class", "hwmon", hwmon)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "name"), []byte(name+"\n"), 0o644))
	for file, val := range temps {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(val+"\n"), 0o644))
	}
}

func TestReadCPUTemp_Coretemp(t *testing.T) {
	sys := t.TempDir()
	writeHwmon(t, sys, "hwmon0", "coretemp", map[string]string{
		"temp1_input": "40000",
		"temp2_input": "55000",
	})
	writeHwmon(t, sys, "hwmon1", "nvme", map[string]string{
		"temp1_input": "60000",
	})
	v, ok := ReadCPUTemp(sys)
	require.True(t, ok)
	require.InDelta(t, 55.0, v, 1e-9)
}

func TestReadCPUTemp_None(t *testing.T) {
	_, ok := ReadCPUTemp(t.TempDir())
	require.False(t, ok)
}
