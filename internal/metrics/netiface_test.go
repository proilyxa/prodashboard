package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsPhysicalIface(t *testing.T) {
	sys := t.TempDir()
	net := filepath.Join(sys, "class", "net")

	require.NoError(t, os.MkdirAll(filepath.Join(net, "eno1", "device"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(net, "br0"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(net, "veth123"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(net, "lo"), 0o755))

	require.True(t, IsPhysicalIface(sys, "eno1"))
	require.False(t, IsPhysicalIface(sys, "br0"))
	require.False(t, IsPhysicalIface(sys, "veth123"))
	require.False(t, IsPhysicalIface(sys, "lo"))
	require.False(t, IsPhysicalIface(sys, "missing"))
}
