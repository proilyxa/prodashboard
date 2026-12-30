package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/auth"
)

func TestAuthRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	require.NoError(t, err)
	hash, sessions, err := s.LoadAuth()
	require.NoError(t, err)
	require.Empty(t, hash)
	require.Empty(t, sessions)

	a, b := auth.Session{ID: "a", Created: time.Unix(100, 0)}, auth.Session{ID: "b", Created: time.Unix(200, 0)}
	require.NoError(t, s.SetPassword("h1", []auth.Session{a}))
	require.NoError(t, s.AddSession(b))
	require.NoError(t, s.Close())

	s, err = Open(path)
	require.NoError(t, err)
	defer s.Close()
	hash, sessions, err = s.LoadAuth()
	require.NoError(t, err)
	require.Equal(t, "h1", hash)
	require.ElementsMatch(t, []auth.Session{a, b}, sessions)

	require.NoError(t, s.DeleteSessions([]string{"a"}))
	_, sessions, _ = s.LoadAuth()
	require.Equal(t, []auth.Session{b}, sessions)

	require.NoError(t, s.SetPassword("", nil))
	hash, sessions, err = s.LoadAuth()
	require.NoError(t, err)
	require.Empty(t, hash)
	require.Empty(t, sessions)
}

func TestNewDatabaseIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(path)
	require.NoError(t, err)
	defer s.Close()
	require.NoError(t, s.SetPassword("hash", nil))
	for _, ext := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + ext)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), ext)
	}
}
