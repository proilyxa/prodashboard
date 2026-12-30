package gpu

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGPUMemTempJSONTag(t *testing.T) {
	v := 84.0
	b, err := json.Marshal(GPU{MemTempCelsius: &v})
	require.NoError(t, err)
	require.Contains(t, string(b), `"mem_temp_celsius":84`)
}

func TestGPUMemTempJSONNil(t *testing.T) {
	b, err := json.Marshal(GPU{})
	require.NoError(t, err)
	require.Contains(t, string(b), `"mem_temp_celsius":null`)
}
