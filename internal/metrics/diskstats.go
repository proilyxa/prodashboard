package metrics

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type DiskIO struct {
	ReadSectors, WriteSectors uint64
}

func ReadDiskStats(procPath string) (map[string]DiskIO, error) {
	f, err := os.Open(filepath.Join(procPath, "diskstats"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]DiskIO{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 10 {
			continue
		}
		rd, err1 := strconv.ParseUint(fs[5], 10, 64)
		wr, err2 := strconv.ParseUint(fs[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out[fs[2]] = DiskIO{ReadSectors: rd, WriteSectors: wr}
	}
	return out, sc.Err()
}
