package webhandlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeAgents struct {
	urls []string
	err  error
}

func (f *fakeAgents) UpdateGPUAgent(_ context.Context, url string) error {
	f.urls = append(f.urls, url)
	return f.err
}

func TestUpdateGPUAgent(t *testing.T) {
	agents := &fakeAgents{}
	api := NewAPI(fakeSource{}, &recHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	call := func(body string, header bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/gpu/agents/update", strings.NewReader(body))
		if header {
			req.Header.Set("X-Requested-With", "fetch")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	const body = `{"url":"http://10.0.0.5:9101"}`
	require.Equal(t, http.StatusServiceUnavailable, call(body, true).Code)
	api.SetAgentUpdater(agents)
	require.Equal(t, http.StatusForbidden, call(body, false).Code)
	require.Equal(t, http.StatusBadRequest, call("{", true).Code)
	require.Equal(t, http.StatusAccepted, call(body, true).Code)
	require.Equal(t, []string{"http://10.0.0.5:9101"}, agents.urls)

	agents.err = errors.New("the agent does not answer")
	rec := call(body, true)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "does not answer")
}
