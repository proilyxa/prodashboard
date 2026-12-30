package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseZpoolList(t *testing.T) {
	out := []byte("tank\t8000000000000\t2000000000000\t6000000000000\tONLINE\n" +
		"backup\t4000000000000\t1000000000000\t3000000000000\tDEGRADED\n")
	pools := parseZpoolList(out)
	require.Len(t, pools, 2)
	require.Equal(t, "tank", pools[0].Name)
	require.Equal(t, uint64(8000000000000), pools[0].Size)
	require.Equal(t, uint64(2000000000000), pools[0].Alloc)
	require.Equal(t, "ONLINE", pools[0].Health)
	require.Equal(t, "backup", pools[1].Name)
	require.Equal(t, "DEGRADED", pools[1].Health)
}

func TestParseZpoolMembers(t *testing.T) {
	out := []byte(`  pool: tank
 state: ONLINE
config:

	NAME          STATE     READ WRITE CKSUM
	tank          ONLINE       0     0     0
	  mirror-0    ONLINE       0     0     0
	    /dev/sda1  ONLINE       0     0     0
	    /dev/sdb1  ONLINE       0     0     0
	  mirror-1    ONLINE       0     0     0
	    /dev/nvme0n1p1  ONLINE   0     0     0
	    /dev/nvme1n1p1  ONLINE   0     0     0

errors: No known data errors
`)
	members := parseZpoolMembers(out)
	require.Equal(t, []string{"sda", "sdb", "nvme0n1", "nvme1n1"}, members)
}

func TestParseZpoolMembers_None(t *testing.T) {
	require.Empty(t, parseZpoolMembers([]byte("no devices here\n")))
}
