package store_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func dates(ds []time.Time) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

func TestDataDays_LocalDaysFromBothTiers(t *testing.T) {
	s := openStore(t)
	require.NoError(t, s.Insert(fullSnap(time.Date(2026, 10, 20, 12, 0, 10, 0, time.UTC), 10, 40, 30, 5)))
	require.NoError(t, s.Rollup(time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)))
	require.NoError(t, s.PruneTiers(time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC), time.Time{}, time.Time{}))
	require.Equal(t, int64(0), rawLeft(t, s))
	require.NoError(t, s.Insert(fullSnap(time.Date(2026, 10, 22, 23, 30, 0, 0, time.UTC), 10, 40, 30, 5)))

	moscow, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)

	utc, err := s.DataDays(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), time.UTC)
	require.NoError(t, err)
	require.Equal(t, []string{"2026-10-20", "2026-10-22"}, dates(utc))

	msk, err := s.DataDays(time.Date(2026, 10, 1, 0, 0, 0, 0, moscow), time.Date(2026, 10, 31, 0, 0, 0, 0, moscow), moscow)
	require.NoError(t, err)
	require.Equal(t, []string{"2026-10-20", "2026-10-23"}, dates(msk))
	require.Equal(t, moscow, msk[0].Location())

	oldest, newest, ok, err := s.HistoryBounds()
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, oldest.Equal(time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)), oldest)
	require.True(t, newest.Equal(time.Date(2026, 10, 22, 23, 30, 0, 0, time.UTC)), newest)
}

func TestDataDays_EmptyHistory(t *testing.T) {
	s := openStore(t)
	days, err := s.DataDays(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), time.UTC)
	require.NoError(t, err)
	require.Empty(t, days)
	_, _, ok, err := s.HistoryBounds()
	require.NoError(t, err)
	require.False(t, ok)
}
