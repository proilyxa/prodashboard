package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGPUCards_SeededFromHistoryAndEnergy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	require.NoError(t, err)
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	exec := func(q string, args ...any) {
		_, err := s.db.Exec(q, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO gpu_samples_1m(ts, card_key, name, source, n) VALUES (?, 'vm#0', 'RTX 4070', 'vm', 30)`, at.Add(-48*time.Hour).UnixNano())
	exec(`INSERT INTO gpu_samples(ts, card_key, name, source) VALUES (?, 'vm#0', 'RTX 5070 Ti', 'vm')`, at.UnixNano())
	exec(`INSERT INTO energy_hourly(hour, component, currency, wh, cost) VALUES (?, 'gpu:old:9101#0', '', 5, 0), (?, 'cpu', '', 5, 0)`, at.Unix(), at.Unix())
	exec(`DROP TABLE gpu_cards`)
	require.NoError(t, s.Close())

	s, err = Open(path)
	require.NoError(t, err)
	defer s.Close()
	cards, err := s.GPUCards()
	require.NoError(t, err)
	require.ElementsMatch(t, []GPUCard{
		{Key: "vm#0", Name: "RTX 5070 Ti", Source: "vm", LastSeen: at},
		{Key: "old:9101#0", Source: "old:9101", LastSeen: at},
	}, cards)
}

func TestGPUCards_RollupUpdatesAndPruneKeeps(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer s.Close()
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	_, err = s.db.Exec(`INSERT INTO gpu_samples(ts, card_key, name, source) VALUES (?, 'vm#0', 'RTX 5070 Ti', 'vm')`, at.UnixNano())
	require.NoError(t, err)
	require.NoError(t, s.Rollup(at.Add(time.Minute)))
	later := at.Add(1000 * time.Hour)
	require.NoError(t, s.PruneTiers(later, later, later))
	cards, err := s.GPUCards()
	require.NoError(t, err)
	require.Equal(t, []GPUCard{{Key: "vm#0", Name: "RTX 5070 Ti", Source: "vm", LastSeen: at}}, cards)
}
