package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParsePerfConfig(t *testing.T) {
	cfg, ok := parsePerfConfig("config=0x100000\n")
	require.True(t, ok)
	require.Equal(t, uint64(0x100000), cfg)

	_, ok = parsePerfConfig("event=0x3c,umask=0x1")
	require.False(t, ok)
	_, ok = parsePerfConfig("config=0x1,config1=0x2")
	require.False(t, ok)
}
