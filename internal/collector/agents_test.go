package collector

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/settings"
)

func TestAgentLinks(t *testing.T) {
	l := agentLinks{}
	t0 := time.Now()
	ok := []gpu.AgentResult{{URL: "a", GPUs: make([]gpu.GPU, 2)}}
	bad := []gpu.AgentResult{{URL: "a", Err: "no response"}}

	require.Equal(t, gpu.AgentConnecting, l.update(bad, t0)[0].State)
	require.Equal(t, gpu.AgentOffline, l.update(bad, t0.Add(agentGrace))[0].State)

	st := l.update(ok, t0.Add(time.Minute))[0]
	require.Equal(t, gpu.AgentOnline, st.State)
	require.Equal(t, 2, st.Cards)
	require.True(t, st.Outdated)
	cur := []gpu.AgentResult{{URL: "a", Version: gpu.AgentVersion}}
	require.False(t, l.update(cur, t0.Add(time.Minute))[0].Outdated)
	l.update(ok, t0.Add(time.Minute))

	require.Equal(t, gpu.AgentOnline, l.update(bad, t0.Add(time.Minute+time.Second))[0].State)
	st = l.update(bad, t0.Add(2*time.Minute))[0]
	require.Equal(t, gpu.AgentOffline, st.State)
	require.Equal(t, "no response", st.Error)
	require.Equal(t, t0.Add(time.Minute), *st.LastSeen)

	require.Empty(t, l.update(nil, t0.Add(3*time.Minute)))
	require.Empty(t, l)
}

func TestApplyCardSettings_DoesNotTouchCache(t *testing.T) {
	cache := []gpu.GPU{{Key: "a#0", Name: "A"}, {Key: "b#0", Name: "B"}}
	out := applyCardSettings(cache, map[string]settings.GPUCard{"a#0": {Alias: "Games", Hidden: true}})
	require.Equal(t, "Games", out[0].Alias)
	require.True(t, out[0].Hidden)
	require.Empty(t, out[1].Alias)
	require.Empty(t, cache[0].Alias)
}
