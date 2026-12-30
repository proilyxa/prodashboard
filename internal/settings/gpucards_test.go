package settings

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
)

func TestGPUCardsAndMuted_NormalizeAndValidate(t *testing.T) {
	s := Settings{
		GPUCards:    map[string]GPUCard{"a#0": {Alias: "  Games "}, "b#0": {Alias: " "}, "c#0": {Hidden: true}},
		HealthMuted: []string{"y", "x", "y"},
	}.normalize()
	require.Equal(t, map[string]GPUCard{"a#0": {Alias: "Games"}, "c#0": {Hidden: true}}, s.GPUCards)
	require.Equal(t, []string{"x", "y"}, s.HealthMuted)

	s = Settings{}.normalize()
	require.NotNil(t, s.GPUCards)
	require.NotNil(t, s.HealthMuted)

	c := Settings{GPUCards: map[string]GPUCard{"a": {}}}.clone()
	delete(c.GPUCards, "a")
	require.Empty(t, c.GPUCards)
}

func TestValidate_LongAlias(t *testing.T) {
	s := Settings{GPUCards: map[string]GPUCard{"a#0": {Alias: strings.Repeat("я", maxAliasLen+1)}}}
	found := false
	for _, e := range s.Validate() {
		found = found || e.Field == "gpu_cards"
	}
	require.True(t, found)
}

func TestOverviewCard_DefaultsOnForOldSettings(t *testing.T) {
	m, err := NewManager(oldRow(`{"energy":{"counter_enabled":false}}`), Defaults(config.Config{Timezone: "UTC"}))
	require.NoError(t, err)
	require.False(t, m.Get().Energy.CounterEnabled)
	require.True(t, m.Get().Energy.OverviewCard)
}

type oldRow string

func (r oldRow) LoadSettings() ([]byte, bool, error) { return []byte(r), true, nil }
func (oldRow) SaveSettings([]byte) error             { return nil }
