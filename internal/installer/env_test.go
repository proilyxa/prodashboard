package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckAddr(t *testing.T) {
	for _, ok := range []string{":3011", "127.0.0.1:80", "[::1]:3011", "0.0.0.0:3011"} {
		require.NoError(t, checkAddr(ok), ok)
	}
	for _, bad := range []string{"", "3011", ":0", ":99999", "host name:1", ":80\nX=1", "nas:3011", ":http"} {
		require.Error(t, checkAddr(bad), bad)
	}
}

func TestWriteEnvKeepsUserEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	read := func() string {
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(b)
	}
	require.NoError(t, writeEnv(path, "", ":3011"))
	require.Contains(t, read(), "\nADDR=:3011\n")

	require.NoError(t, os.WriteFile(path, []byte("# mine\nADDR=:1\nTZ=UTC\n"), 0o644))
	require.NoError(t, writeEnv(path, "", ":3011"))
	require.Equal(t, "# mine\nADDR=:1\nTZ=UTC\n", read())
	require.NoError(t, writeEnv(path, ":2", ":3011"))
	require.Equal(t, "# mine\nADDR=:2\nTZ=UTC\n", read())

	require.NoError(t, os.WriteFile(path, []byte("TZ=UTC\n"), 0o644))
	require.NoError(t, writeEnv(path, ":2", ":3011"))
	require.Equal(t, "ADDR=:2\nTZ=UTC\n", read())
}

func TestFailedReinstallRestoresFiles(t *testing.T) {
	dir := t.TempDir()
	exe, env := filepath.Join(dir, "prodashboard"), filepath.Join(dir, ".env")
	require.NoError(t, os.WriteFile(exe, []byte("old"), 0o755))
	require.NoError(t, os.WriteFile(env, []byte("ADDR=:1"), 0o600))
	saved, err := saveFiles(exe, env, filepath.Join(dir, "missing"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(exe, []byte("new"), 0o755))
	require.NoError(t, writeEnv(env, ":2", ":3011"))

	require.NoError(t, restoreFiles(saved))
	data, err := os.ReadFile(exe)
	require.NoError(t, err)
	require.Equal(t, "old", string(data))
	info, err := os.Stat(env)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.NoFileExists(t, filepath.Join(dir, "missing"))
}

func TestOnlyADatabaseInsideTheFolderIsPurged(t *testing.T) {
	for value, want := range map[string]string{
		"": "/opt/x/metrics.db", "data/my.db": "/opt/x/data/my.db", "/opt/x/my.db": "/opt/x/my.db",
		"/srv/my.db": "outside", "../y/my.db": "outside", "/opt/xy/my.db": "outside",
	} {
		path, inside := databasePath("/opt/x", value)
		if want == "outside" {
			require.False(t, inside, value)
			continue
		}
		require.True(t, inside, value)
		require.Equal(t, want, path)
	}
}
