package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var pmtGraphicsTemp = map[uint64]int64{
	0x130670b2: 20*8 + 1,
	0x1306a0b4: 20*8 + 1,
	0x3086000:  15*8 + 7,
}

func ReadPMTGraphicsTemp(sysRoot string) (float64, bool) {
	dirs, _ := filepath.Glob(filepath.Join(sysRoot, "class", "intel_pmt", "telem*"))
	for _, d := range dirs {
		raw := strings.TrimSpace(readString(filepath.Join(d, "guid")))
		guid, err := strconv.ParseUint(strings.TrimPrefix(raw, "0x"), 16, 64)
		if err != nil {
			continue
		}
		off, ok := pmtGraphicsTemp[guid]
		if !ok {
			continue
		}
		f, err := os.Open(filepath.Join(d, "telem"))
		if err != nil {
			continue
		}
		var b [1]byte
		_, err = f.ReadAt(b[:], off)
		f.Close()
		if err != nil {
			continue
		}
		if t := int8(b[0]); t > 0 && t < 125 {
			return float64(t), true
		}
	}
	return 0, false
}
