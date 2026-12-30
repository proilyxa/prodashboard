package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
)

func TestLoadDotEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte(`# dashboard port
ADDR=:3006
export TZ="Europe/Minsk"
ENERGY_PRICE=0.3 # per kWh
GPU_AGENTS='http://10.0.0.5:9101'

DB_PATH=/from/file.db
`), 0o600))
	for _, k := range []string{"ADDR", "TZ", "ENERGY_PRICE", "GPU_AGENTS"} {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
	t.Setenv("DB_PATH", "/from/shell.db")

	loaded, err := config.LoadDotEnv(path)
	require.NoError(t, err)
	require.True(t, loaded)
	require.Equal(t, ":3006", os.Getenv("ADDR"))
	require.Equal(t, "Europe/Minsk", os.Getenv("TZ"))
	require.Equal(t, "0.3", os.Getenv("ENERGY_PRICE"))
	require.Equal(t, "http://10.0.0.5:9101", os.Getenv("GPU_AGENTS"))
	require.Equal(t, "/from/shell.db", os.Getenv("DB_PATH"))
}

func TestLoadDotEnv_MissingFile(t *testing.T) {
	loaded, err := config.LoadDotEnv(filepath.Join(t.TempDir(), ".env"))
	require.NoError(t, err)
	require.False(t, loaded)
}

func TestLoadDotEnv_BadLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte("ADDR=:3006\nnot a pair\n"), 0o600))
	_, err := config.LoadDotEnv(path)
	require.ErrorContains(t, err, ".env:2")
}

func TestLoadDotEnv_RelativeDatabaseAndQuotedValue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(path, []byte("DB_PATH=data/my.db\nADDR=\":3006\" # port\n"), 0o600))
	for _, k := range []string{"ADDR", "DB_PATH"} {
		t.Setenv(k, "")
		require.NoError(t, os.Unsetenv(k))
	}
	_, err := config.LoadDotEnv(path)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "data/my.db"), os.Getenv("DB_PATH"))
	require.Equal(t, ":3006", os.Getenv("ADDR"))
}
