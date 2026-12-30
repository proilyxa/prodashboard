package webhandlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type fakeEnergy struct {
	from, to time.Time
	periods  int
	resetAt  time.Time
}

func (f *fakeEnergy) Summary(now time.Time) (energy.Summary, error) {
	return energy.Summary{Today: energy.Totals{Wh: 1500, Cost: map[string]float64{"RUB": 9.75}}}, nil
}

func (f *fakeEnergy) Period(from, to time.Time) (energy.Totals, error) {
	f.from, f.to = from, to
	f.periods++
	return energy.Totals{Wh: 42, Cost: map[string]float64{}}, nil
}

func (f *fakeEnergy) Months(now time.Time) ([]energy.MonthView, error) {
	at := time.Date(2026, 10, 1, 0, 5, 0, 0, time.UTC)
	return []energy.MonthView{
		{Month: "2026-10", Totals: energy.Totals{Wh: 10}},
		{Month: "2026-09", Closed: true, ClosedAt: &at, Totals: energy.Totals{Wh: 20, Cost: map[string]float64{"RUB": 1}}},
	}, nil
}

func (f *fakeEnergy) CounterView() (*metrics.CounterView, error) {
	return &metrics.CounterView{Since: f.resetAt, Cost: map[string]float64{}}, nil
}

func (f *fakeEnergy) ResetCounter(now time.Time) error { f.resetAt = now; return nil }

func newEnergyAPI(t *testing.T, e EnergySource) (*http.ServeMux, *settings.Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	d := settings.Defaults(config.Config{})
	d.Energy.Currency = "EUR"
	d.Energy.PriceDay = 0.3
	m, err := settings.NewManager(st, d)
	require.NoError(t, err)
	api := NewAPI(fakeSource{}, &recHist{})
	api.SetSettings(m)
	api.SetEnergy(e)
	mux := http.NewServeMux()
	api.Register(mux)
	return mux, m
}

func TestEnergy_RangeAndContractShape(t *testing.T) {
	f := &fakeEnergy{}
	mux, _ := newEnergyAPI(t, f)
	rec := do(mux, http.MethodGet, "/api/energy?range=24h", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.InDelta(t, (24 * time.Hour).Seconds(), f.to.Sub(f.from).Seconds(), 1)

	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	for _, k := range []string{"period", "today", "yesterday", "this_month", "last_month", "currency", "has_tariff"} {
		require.Contains(t, body, k)
	}
	require.JSONEq(t, `"EUR"`, string(body["currency"]))
	require.JSONEq(t, `true`, string(body["has_tariff"]))
	var today energy.Totals
	require.NoError(t, json.Unmarshal(body["today"], &today))
	require.InDelta(t, 1500, today.Wh, 1e-9)
	require.InDelta(t, 9.75, today.Cost["RUB"], 1e-9)
	var period map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body["period"], &period))
	for _, k := range []string{"wh", "cost", "components"} {
		require.Contains(t, period, k)
	}
}

func TestEnergy_FromToAndBadPeriod(t *testing.T) {
	f := &fakeEnergy{}
	mux, m := newEnergyAPI(t, f)
	from := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	to := from.Add(90 * time.Minute)
	q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}}
	rec := do(mux, http.MethodGet, "/api/energy?"+q.Encode(), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, from.Equal(f.from))
	require.True(t, to.Equal(f.to))

	bad := url.Values{"from": {to.Format(time.RFC3339)}, "to": {from.Format(time.RFC3339)}}
	rec = do(mux, http.MethodGet, "/api/energy?"+bad.Encode(), "")
	require.Equal(t, http.StatusBadRequest, rec.Code)
	var e map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &e))
	require.True(t, isEnglishMessage(e["error"]), e["error"])
	require.Equal(t, 1, f.periods)

	s := m.Get()
	s.Energy.PriceDay = 0
	errs, err := m.Update(s)
	require.NoError(t, err)
	require.Empty(t, errs)
	rec = do(mux, http.MethodGet, "/api/energy", "")
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.JSONEq(t, `false`, string(body["has_tariff"]))
}

func TestEnergyMonths_CurrentAndJournal(t *testing.T) {
	mux, _ := newEnergyAPI(t, &fakeEnergy{})
	rec := do(mux, http.MethodGet, "/api/energy/months", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var months []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &months))
	require.Len(t, months, 2)
	require.JSONEq(t, `"2026-10"`, string(months[0]["month"]))
	require.JSONEq(t, `false`, string(months[0]["closed"]))
	require.NotContains(t, months[0], "closed_at")
	require.JSONEq(t, `true`, string(months[1]["closed"]))
	require.Contains(t, months[1], "closed_at")
	for _, k := range []string{"wh", "cost", "components"} {
		require.Contains(t, months[1], k)
	}
}

func TestCounterReset_PostResetsAndReturnsView(t *testing.T) {
	f := &fakeEnergy{}
	mux, _ := newEnergyAPI(t, f)
	before := time.Now()
	rec := postReset(mux, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.False(t, f.resetAt.Before(before))
	var v metrics.CounterView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v))
	require.True(t, v.Since.Equal(f.resetAt))

	require.Equal(t, http.StatusMethodNotAllowed, do(mux, http.MethodGet, "/api/energy/counter/reset", "").Code)
}

func TestEnergy_NotConfiguredIs503(t *testing.T) {
	api := NewAPI(fakeSource{}, &recHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	require.Equal(t, http.StatusServiceUnavailable, do(mux, http.MethodGet, "/api/energy", "").Code)
	require.Equal(t, http.StatusServiceUnavailable, do(mux, http.MethodGet, "/api/energy/months", "").Code)
	require.Equal(t, http.StatusServiceUnavailable, postReset(mux, true).Code)
}

func postReset(mux *http.ServeMux, withHeader bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/energy/counter/reset", strings.NewReader(""))
	if withHeader {
		req.Header.Set("X-Requested-With", "fetch")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestCounterReset_CrossSiteFormIsForbidden(t *testing.T) {
	f := &fakeEnergy{}
	mux, _ := newEnergyAPI(t, f)
	req := httptest.NewRequest(http.MethodPost, "/api/energy/counter/reset", strings.NewReader("x=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.True(t, f.resetAt.IsZero())

	require.Equal(t, http.StatusForbidden, postReset(mux, false).Code)
	require.True(t, f.resetAt.IsZero())
	require.Equal(t, http.StatusOK, postReset(mux, true).Code)
	require.False(t, f.resetAt.IsZero())
}
