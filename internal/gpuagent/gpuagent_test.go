package gpuagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/update"
)

type fakeUpdater struct {
	state update.State
	err   error
	calls int
}

func (f *fakeUpdater) State() update.State           { return f.state }
func (f *fakeUpdater) Upgrade(context.Context) error { f.calls++; return f.err }

func TestAgentUpdate(t *testing.T) {
	upd := &fakeUpdater{state: update.State{Mode: update.ModeNative, Current: "v1.1.0"}}
	cards := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) })
	srv := httptest.NewServer(handler(context.Background(), cards, upd))
	defer srv.Close()
	ctx := context.Background()
	reported := func() gpu.AgentUpdate {
		return gpu.PollAgents(ctx, []string{srv.URL}, time.Second)[0].Update
	}

	require.Equal(t, gpu.AgentUpdate{Build: "v1.1.0", Update: gpu.AgentUpdateReady}, reported())
	require.NoError(t, gpu.RequestAgentUpdate(ctx, srv.URL+"/"))
	upd.err = update.ErrBusy
	require.NoError(t, gpu.RequestAgentUpdate(ctx, srv.URL))
	upd.err = update.ErrManual
	require.ErrorContains(t, gpu.RequestAgentUpdate(ctx, srv.URL), "by hand")
	require.Equal(t, 3, upd.calls)

	upd.state.Busy = true
	require.Equal(t, gpu.AgentUpdateBusy, reported().Update)
	upd.state.Busy, upd.state.Error = false, "Отказано\nв доступе"
	require.Equal(t, gpu.AgentUpdate{Build: "v1.1.0", Update: gpu.AgentUpdateFailed, UpdateError: "Отказано\nв доступе"}, reported())
	upd.state.Mode = update.ModeDev
	require.Equal(t, gpu.AgentUpdateManual, reported().Update)

	proxy := httptest.NewServer(http.RedirectHandler(srv.URL+"/gpu", http.StatusFound))
	defer proxy.Close()
	redirected := gpu.PollAgents(ctx, []string{proxy.URL}, time.Second)[0]
	require.Empty(t, redirected.Err)
	require.Empty(t, redirected.Update, "the update request would go to the redirecting server")

	res, err := http.Post(srv.URL+"/update", "", nil)
	require.NoError(t, err)
	res.Body.Close()
	require.Equal(t, http.StatusForbidden, res.StatusCode)
	require.Equal(t, 3, upd.calls)
}

func TestOlderAgentCannotUpdate(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /gpu", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	require.Empty(t, gpu.PollAgents(context.Background(), []string{srv.URL}, time.Second)[0].Update)
	require.ErrorContains(t, gpu.RequestAgentUpdate(context.Background(), srv.URL), "by hand")
}
