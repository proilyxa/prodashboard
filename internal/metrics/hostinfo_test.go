package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadOSRelease_PrettyNamePreferred(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "os-release")
	require.NoError(t, os.WriteFile(path, []byte(
		"NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n"), 0o644))
	require.Equal(t, "Ubuntu 24.04.1 LTS", readOSRelease(path))
}

func TestReadOSRelease_FallsBackToName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "os-release")
	require.NoError(t, os.WriteFile(path, []byte("NAME=\"Alpine Linux\"\n"), 0o644))
	require.Equal(t, "Alpine Linux", readOSRelease(path))
}

func TestReadOSRelease_Missing(t *testing.T) {
	require.Equal(t, "", readOSRelease(filepath.Join(t.TempDir(), "nope")))
}

func TestReadCPUInfo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cpuinfo")
	content := `processor	: 0
model name	: Intel(R) Core(TM) i5-8400 CPU @ 2.80GHz
cores		: 6

processor	: 1
model name	: Intel(R) Core(TM) i5-8400 CPU @ 2.80GHz
`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	model, logical := readCPUInfo(path)
	require.Equal(t, "Intel(R) Core(TM) i5-8400 CPU @ 2.80GHz", model)
	require.Equal(t, 2, logical)
}

func TestReadUptime(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "uptime"), []byte("123456.78 98765.43\n"), 0o644))
	require.Equal(t, uint64(123456), ReadUptime(dir))
	require.Equal(t, uint64(0), ReadUptime(t.TempDir()))
}

func TestCollectHost_SynologyVersion(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "etc.defaults", "VERSION"),
		"majorversion=\"7\"\nbuildnumber=\"90080\"\nsmallfixnumber=\"1\"\nproductversion=\"7.4.1\"\nos_name=\"DSM\"\n")
	h := CollectHost(t.TempDir(), root)
	require.NotNil(t, h)
	require.Equal(t, "DSM 7.4.1-90080 Update 1", h.OS)

	writeFile(t, filepath.Join(root, "etc.defaults", "VERSION"), "buildnumber=\"69057\"\nsmallfixnumber=\"0\"\nproductversion=\"7.2.1\"\n")
	require.Equal(t, "DSM 7.2.1-69057", CollectHost(t.TempDir(), root).OS)
}
