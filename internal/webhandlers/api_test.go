package webhandlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/store"
)

type fakeSource struct{ snap metrics.Snapshot }

func (f fakeSource) Current() metrics.Snapshot { return f.snap }
func (f fakeSource) Subscribe() (<-chan metrics.Snapshot, func()) {
	ch := make(chan metrics.Snapshot)
	return ch, func() {}
}
func (f fakeSource) SubscribeCores() (<-chan []metrics.Core, func()) {
	ch := make(chan []metrics.Core)
	return ch, func() {}
}

func (f fakeSource) SubscribeProcesses() (<-chan []metrics.Process, func()) {
	ch := make(chan []metrics.Process)
	return ch, func() {}
}

type fakeHist struct{ points []store.Point }

func (f fakeHist) History(from, to time.Time, maxPoints int) ([]store.Point, error) {
	return f.points, nil
}

func TestHandleCurrent(t *testing.T) {
	snap := metrics.Snapshot{CPU: &metrics.CPU{UsagePercent: 42}}
	api := NewAPI(fakeSource{snap: snap}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/current", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var got metrics.Snapshot
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.NotNil(t, got.CPU)
	require.InDelta(t, 42.0, got.CPU.UsagePercent, 1e-9)
}

func TestHandleHistory(t *testing.T) {
	hist := fakeHist{points: []store.Point{
		{Time: time.Now(), CPUPercent: 12},
	}}
	api := NewAPI(fakeSource{}, hist)
	mux := http.NewServeMux()
	api.Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/history?range=6h", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var pts []store.Point
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &pts))
	require.Len(t, pts, 1)
	require.InDelta(t, 12.0, pts[0].CPUPercent, 1e-9)
}

func TestHealthz(t *testing.T) {
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body map[string]bool
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body["ok"])
}

func TestCPUStreamHeaders(t *testing.T) {
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/stream/cpu", nil)
	rec := httptest.NewRecorder()
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	cancel()
	mux.ServeHTTP(rec, req)

	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
}

func TestProcessStreamHeaders(t *testing.T) {
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/stream/processes", nil)
	rec := httptest.NewRecorder()
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	cancel()
	mux.ServeHTTP(rec, req)

	require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
}

func TestRangeToDuration(t *testing.T) {
	require.Equal(t, time.Hour, rangeToDuration("1h"))
	require.Equal(t, 6*time.Hour, rangeToDuration("6h"))
	require.Equal(t, 24*time.Hour, rangeToDuration("24h"))
	require.Equal(t, 7*24*time.Hour, rangeToDuration("7d"))
	require.Equal(t, time.Hour, rangeToDuration("bogus"))
}
