package gpu

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSanitizeTemp(t *testing.T) {
	require.Nil(t, sanitizeTemp(0))
	require.Nil(t, sanitizeTemp(125))
	require.Nil(t, sanitizeTemp(200))
	require.Nil(t, sanitizeTemp(-5))
	got := sanitizeTemp(84)
	require.NotNil(t, got)
	require.InDelta(t, 84, *got, 1e-9)
}

func le8(b []byte) []byte {
	out := make([]byte, 8)
	copy(out, b)
	return out
}

func TestFieldValueTempCelsius_UnsignedInt(t *testing.T) {
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw, 84)
	got := fieldValueTempCelsius(nvmlValueTypeUnsignedInt, raw)
	require.NotNil(t, got)
	require.InDelta(t, 84, *got, 1e-9)
}

func TestFieldValueTempCelsius_Double(t *testing.T) {
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint64(raw, math.Float64bits(72.0))
	got := fieldValueTempCelsius(nvmlValueTypeDouble, raw)
	require.NotNil(t, got)
	require.InDelta(t, 72, *got, 1e-9)
}

func TestFieldValueTempCelsius_OutOfRange(t *testing.T) {
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw, 0)
	require.Nil(t, fieldValueTempCelsius(nvmlValueTypeUnsignedInt, raw))
	binary.LittleEndian.PutUint32(raw, 4000)
	require.Nil(t, fieldValueTempCelsius(nvmlValueTypeUnsignedInt, raw))
}

func TestFieldValueTempCelsius_ShortBuffer(t *testing.T) {
	require.Nil(t, fieldValueTempCelsius(nvmlValueTypeUnsignedInt, le8(nil)[:3]))
}

func TestNvmlString(t *testing.T) {
	require.Equal(t, "GeForce RTX 3080", nvmlString([]byte("GeForce RTX 3080\x00\x00garbage")))
	require.Equal(t, "", nvmlString([]byte{0, 1, 2}))
	require.Equal(t, "abc", nvmlString([]byte("abc")))
}
