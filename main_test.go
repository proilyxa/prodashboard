package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type fakeTiers struct {
	mu      sync.Mutex
	rollups int
	prunes  [][3]time.Time
	order   []string
	broken  error
}

func (f *fakeTiers) Rollup(now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rollups++
	f.order = append(f.order, "rollup")
	return f.broken
}

func (f *fakeTiers) PruneTiers(raw, rollup, hourly time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prunes = append(f.prunes, [3]time.Time{raw, rollup, hourly})
	f.order = append(f.order, "prune")
	return nil
}

func (f *fakeTiers) closeMonths(now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, "close-months")
	return nil
}

func TestMaintenance_RollupAndPruneRightAtStartBySettings(t *testing.T) {
	s := settings.Defaults(config.Config{Retention: 168 * time.Hour})
	f := &fakeTiers{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		runMaintenance(ctx, f, func() settings.Settings { return s }, f.closeMonths)
	}()
	defer func() { cancel(); <-done }()

	require.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.prunes) == 1
	}, 2*time.Second, 10*time.Millisecond)

	f.mu.Lock()
	defer f.mu.Unlock()
	require.Equal(t, []string{"rollup", "close-months", "prune"}, f.order[:3])
	p := f.prunes[0]
	day := 24 * time.Hour
	require.WithinDuration(t, start.Add(-7*day), p[0], 2*time.Second)
	require.WithinDuration(t, start.Add(-183*day), p[1], 2*time.Second)
	require.WithinDuration(t, start.Add(-183*day), p[2], 2*time.Second)
}

func TestMaintenance_CloseMonthsErrorKeepsHourlyEnergy(t *testing.T) {
	s := settings.Defaults(config.Config{Retention: 168 * time.Hour})
	f := &fakeTiers{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	failing := func(now time.Time) error {
		_ = f.closeMonths(now)
		return errors.New("database is locked")
	}
	go func() {
		defer close(done)
		runMaintenance(ctx, f, func() settings.Settings { return s }, failing)
	}()
	defer func() { cancel(); <-done }()

	require.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.prunes) == 1
	}, 2*time.Second, 10*time.Millisecond)

	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.prunes[0]
	require.False(t, p[0].IsZero())
	require.False(t, p[1].IsZero())
	require.True(t, p[2].IsZero())
}

func TestMaintenance_FailedRollupKeepsRawHistory(t *testing.T) {
	f := &fakeTiers{broken: errors.New("disk full")}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runMaintenance(ctx, f, func() settings.Settings { return settings.Defaults(config.Config{Retention: time.Hour}) }, f.closeMonths)
	require.True(t, f.prunes[0][0].IsZero())
	require.False(t, f.prunes[0][1].IsZero())
}

func TestHourlyCutoff_AtLeast62Days(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	s := settings.Defaults(config.Config{Retention: 24 * time.Hour})
	s.RawRetentionDays = 1
	s.RollupRetentionDays = 10
	_, _, hourly := pruneCutoffs(s, now)
	require.Equal(t, now.Add(-62*24*time.Hour), hourly)
}
