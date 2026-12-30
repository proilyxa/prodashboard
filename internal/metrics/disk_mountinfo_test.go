package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMountinfo_RootMountWinsOverBindOfSubdir(t *testing.T) {
	data := []byte(`` +
		"36 1 9:0 /shared /export/shared rw,relatime - ext4 /dev/md0 rw\n" +
		"35 1 9:0 / /srv/dev-disk-by-uuid-0b7c rw,relatime - ext4 /dev/md0 rw\n" +
		"37 1 9:1 / /srv/dev-disk-by-uuid-7168 rw,relatime - ext4 /dev/md1 rw\n" +
		"38 1 9:1 / /mnt/b rw,relatime - ext4 /dev/md1 rw\n")

	got := parseMountinfo(data)

	require.Equal(t, []HostMount{
		{Mount: "/srv/dev-disk-by-uuid-0b7c", Device: "/dev/md0", FSType: "ext4"},
		{Mount: "/mnt/b", Device: "/dev/md1", FSType: "ext4"},
	}, got)
}
