package gpu

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseNvidiaHost(t *testing.T) {
	cards := ParseNvidiaHost([]byte(
		"00000000:01:00.0, NVIDIA GeForce RTX 5090, 21.50, 38, 3, 512, 32607, 0\n" +
			"00000000:0A:00.0, Tesla P4, [N/A], 44, 0, 0, 8192, [N/A]\n\n"))
	require.Len(t, cards, 2)
	g := cards["0000:01:00.0"]
	require.Equal(t, "NVIDIA GeForce RTX 5090", g.Name)
	require.InDelta(t, 21.5, *g.Watts, 1e-9)
	require.Equal(t, uint64(32607)<<20, *g.MemTotalBytes)
	require.Nil(t, cards["0000:0a:00.0"].Watts)
	require.InDelta(t, 44, *cards["0000:0a:00.0"].TempCelsius, 1e-9)
	require.Empty(t, ParseNvidiaHost([]byte("NVIDIA-SMI has failed because it couldn't communicate with the NVIDIA driver.\n")))
}
