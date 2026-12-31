package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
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
	cur := []gpu.AgentResult{{URL: "a", Version: gpu.AgentVersion, Update: gpu.AgentUpdate{Build: "v1.1.0"}}}
	st = l.update(cur, t0.Add(time.Minute))[0]
	require.False(t, st.Outdated)
	require.Equal(t, "v1.1.0", st.Build)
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

func TestOnlyAnAgentThatOffersItIsUpdated(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { posts++; w.WriteHeader(http.StatusAccepted) }))
	defer srv.Close()
	d := settings.Defaults(config.Config{})
	d.GPUAgents = []string{srv.URL}
	m, err := settings.NewManager(&memPersister{}, d)
	require.NoError(t, err)
	c := &Collector{settings: m}
	require.ErrorIs(t, c.UpdateGPUAgent(context.Background(), srv.URL), ErrAgentCannotUpdate)
	c.agentCache = []gpu.AgentStatus{{URL: srv.URL}}
	require.ErrorIs(t, c.UpdateGPUAgent(context.Background(), srv.URL), ErrAgentCannotUpdate)
	ready := gpu.AgentUpdate{Update: gpu.AgentUpdateReady}
	c.agentCache = []gpu.AgentStatus{{URL: srv.URL, State: gpu.AgentOffline, AgentUpdate: ready}, {URL: "http://10.0.0.9:1", State: gpu.AgentOnline, AgentUpdate: ready}}
	require.ErrorIs(t, c.UpdateGPUAgent(context.Background(), srv.URL), ErrAgentCannotUpdate)
	require.ErrorIs(t, c.UpdateGPUAgent(context.Background(), "http://10.0.0.9:1"), ErrAgentCannotUpdate)
	require.Zero(t, posts)
	c.agentCache = []gpu.AgentStatus{{URL: srv.URL, State: gpu.AgentOnline, AgentUpdate: ready}}
	require.NoError(t, c.UpdateGPUAgent(context.Background(), srv.URL))
	require.Equal(t, 1, posts)
}
