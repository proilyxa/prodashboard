package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseSmartctlTemp_TopLevel(t *testing.T) {
	js := []byte(`{"temperature":{"current":38}}`)
	v, ok := ParseSmartctlTemp(js)
	require.True(t, ok)
	require.InDelta(t, 38.0, v, 1e-9)
}

func TestParseSmartctlTemp_Missing(t *testing.T) {
	_, ok := ParseSmartctlTemp([]byte(`{"device":{"name":"/dev/sda"}}`))
	require.False(t, ok)
}

func TestParseSmartctlTemp_Invalid(t *testing.T) {
	_, ok := ParseSmartctlTemp([]byte(`not json`))
	require.False(t, ok)
}
