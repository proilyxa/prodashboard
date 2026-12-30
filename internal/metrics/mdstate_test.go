package metrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMDState(t *testing.T) {
	write := func(files map[string]string) string {
		dir := t.TempDir()
		for name, v := range files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o644))
		}
		return dir
	}
	require.Nil(t, mdState(t.TempDir()))
	require.Equal(t, &ArrayState{State: "clean", Disks: 2, Missing: 1},
		mdState(write(map[string]string{"array_state": "clean", "raid_disks": "2", "degraded": "1", "sync_action": "idle", "sync_completed": "none"})))
	half := 50.0
	require.Equal(t, &ArrayState{State: "active", Disks: 3, Missing: 1, SyncAction: "recover", SyncPercent: &half},
		mdState(write(map[string]string{"array_state": "active", "raid_disks": "3", "degraded": "1", "sync_action": "recover", "sync_completed": "100 / 200"})))
	require.Equal(t, &ArrayState{State: "clean", Disks: 2}, mdState(write(map[string]string{"array_state": "clean", "raid_disks": "2"})))
}
