package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseLVSThinPools(t *testing.T) {
	out := []byte(`  pve|base-9000-disk-0|21474836480||Vri---tz-k
  pve|data|852878163968|0.43|twi-aotz--
  pve|root|103079215104||-wi-ao----
  pve|swap|8589934592||-wi-ao----
  pve|idle|1073741824||twi---tz--
`)
	pools := parseLVSThinPools(out)
	require.Equal(t, []lvmThinPool{{VG: "pve", LV: "data", Size: 852878163968, DataPct: 0.43}}, pools)
}

func TestParsePVS(t *testing.T) {
	pvs := parsePVS([]byte("  /dev/nvme0n1p3|pve\n  /dev/sda1|vg1\n  /dev/sdb1|vg1\n  /dev/sdc|\n"))
	require.Equal(t, map[string][]string{"pve": {"/dev/nvme0n1p3"}, "vg1": {"/dev/sda1", "/dev/sdb1"}}, pvs)
}

func TestReadPVEThinStorages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "storage.cfg")
	require.NoError(t, os.WriteFile(path, []byte(`dir: local
	path /var/lib/vz
	content iso,vztmpl,backup

lvmthin: local-lvm
	thinpool data
	vgname pve
	content rootdir,images
`), 0o644))
	require.Equal(t, map[string]string{"pve/data": "local-lvm"}, readPVEThinStorages(path))
	require.Empty(t, readPVEThinStorages(filepath.Join(t.TempDir(), "none")))
}
