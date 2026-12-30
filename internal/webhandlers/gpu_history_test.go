package webhandlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/store"
)

type recGPU struct {
	from, to  time.Time
	maxPoints int
	calls     int
}

func (g *recGPU) GPUHistory(from, to time.Time, maxPoints int) ([]store.GPUSeries, error) {
	g.from, g.to, g.maxPoints = from, to, maxPoints
	g.calls++
	w := 42.0
	return []store.GPUSeries{{Key: "vm:9101#0", Name: "RTX 3060", Source: "vm:9101",
		Points: []store.GPUPoint{{Time: from, Watts: &w}}}}, nil
}

func TestGPUHistory_Range(t *testing.T) {
	g := &recGPU{}
	api := NewAPI(fakeSource{}, &recHist{})
	api.SetGPUHistory(g)
	mux := http.NewServeMux()
	api.Register(mux)

	rec := do(mux, http.MethodGet, "/api/gpu/history?range=24h", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var series []store.GPUSeries
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &series))
	require.Len(t, series, 1)
	require.Equal(t, "vm:9101#0", series[0].Key)
	require.InDelta(t, 42.0, *series[0].Points[0].Watts, 1e-9)
	require.InDelta(t, (24 * time.Hour).Seconds(), g.to.Sub(g.from).Seconds(), 1)
	require.Equal(t, 600, g.maxPoints)
}

func TestGPUHistory_FromToAndBadPeriod(t *testing.T) {
	g := &recGPU{}
	api := NewAPI(fakeSource{}, &recHist{})
	api.SetGPUHistory(g)
	mux := http.NewServeMux()
	api.Register(mux)

	from := time.Now().Add(-3 * 24 * time.Hour).Truncate(time.Second)
	to := from.Add(6 * time.Hour)
	q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}}
	rec := do(mux, http.MethodGet, "/api/gpu/history?"+q.Encode(), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, from.Equal(g.from))
	require.True(t, to.Equal(g.to))

	q = url.Values{"from": {to.Format(time.RFC3339)}, "to": {from.Format(time.RFC3339)}}
	rec = do(mux, http.MethodGet, "/api/gpu/history?"+q.Encode(), "")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, isEnglishMessage(body["error"]), body["error"])
	require.Equal(t, 1, g.calls)
}

func TestGPUHistory_StoreWiredByNewAPI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	defer st.Close()
	w := 55.0
	require.NoError(t, st.Insert(metrics.Snapshot{
		Time: time.Now().Add(-time.Minute),
		GPUs: []gpu.GPU{{Key: "vm:9101#0", Name: "RTX 3060", Source: "vm:9101", Watts: &w}},
	}))
	api := NewAPI(fakeSource{}, st)
	mux := http.NewServeMux()
	api.Register(mux)

	rec := do(mux, http.MethodGet, "/api/gpu/history?range=1h", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var series []store.GPUSeries
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &series))
	require.Len(t, series, 1)
	require.Equal(t, "RTX 3060", series[0].Name)
}

func TestGPUHistory_NoSourceIsEmptyList(t *testing.T) {
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	rec := do(mux, http.MethodGet, "/api/gpu/history?range=1h", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `[]`, rec.Body.String())
}
