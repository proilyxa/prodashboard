package metrics

import (
	"context"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectMem_Sane(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("gopsutil mem assertions are Linux-specific")
	}
	m, err := CollectMem(context.Background())
	require.NoError(t, err)
	require.Greater(t, m.TotalBytes, uint64(0))
	require.LessOrEqual(t, m.UsedBytes, m.TotalBytes)
}

func TestCollectCPU_NoError(t *testing.T) {
	c, err := CollectCPU(context.Background())
	require.NoError(t, err)
	require.NotNil(t, c)
}
