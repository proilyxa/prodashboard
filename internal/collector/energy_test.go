package collector

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

func TestTick_EnergyCounterInEverySnapshotOnlyWhenEnabled(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer st.Close()
	sm := testSettings(t, 1, 1, 10, nil)
	update(t, sm, func(s *settings.Settings) { s.Energy.OtherWatts = 3600; s.Energy.CounterEnabled = true })
	meter := energy.NewMeter(st, sm.Get)
	c := New("/nonexistent-sys", "/nonexistent-proc", "/", sm, nil, meter)

	c.tick(context.Background())
	first := c.Current().EnergyCounter
	require.NotNil(t, first)
	c.tick(context.Background())
	second := c.Current().EnergyCounter
	require.NotNil(t, second)
	require.Greater(t, second.Wh, first.Wh)
	require.Equal(t, "other", second.Components[0].Key)

	update(t, sm, func(s *settings.Settings) { s.Energy.CounterEnabled = false })
	c.tick(context.Background())
	require.Nil(t, c.Current().EnergyCounter)
	hourly, err := st.EnergyBetween(second.Since.Add(-2*3600e9), second.Since.Add(2*3600e9))
	require.NoError(t, err)
	require.NotEmpty(t, hourly)
}
