//go:build !windows

package gpu

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCollectNVIDIANVML_NoopOffWindows(t *testing.T) {
	g, ok := collectNVIDIANVML(context.Background())
	require.False(t, ok)
	require.Nil(t, g)
}
