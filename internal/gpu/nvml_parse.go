package gpu

import (
	"encoding/binary"
	"math"
)

const (
	nvmlValueTypeDouble           = 0
	nvmlValueTypeUnsignedInt      = 1
	nvmlValueTypeUnsignedLong     = 2
	nvmlValueTypeUnsignedLongLong = 3
	nvmlValueTypeSignedLongLong   = 4
	nvmlValueTypeSignedInt        = 5
)

func sanitizeTemp(c float64) *float64 {
	if c > 0 && c < 125 {
		return &c
	}
	return nil
}

func fieldValueTempCelsius(valueType uint32, raw []byte) *float64 {
	if len(raw) < 8 {
		return nil
	}
	var c float64
	switch valueType {
	case nvmlValueTypeDouble:
		c = math.Float64frombits(binary.LittleEndian.Uint64(raw))
	case nvmlValueTypeUnsignedLongLong:
		c = float64(binary.LittleEndian.Uint64(raw))
	case nvmlValueTypeSignedLongLong:
		c = float64(int64(binary.LittleEndian.Uint64(raw)))
	case nvmlValueTypeSignedInt:
		c = float64(int32(binary.LittleEndian.Uint32(raw)))
	default:
		c = float64(binary.LittleEndian.Uint32(raw))
	}
	return sanitizeTemp(c)
}

func nvmlString(buf []byte) string {
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}
