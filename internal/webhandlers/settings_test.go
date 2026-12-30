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
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

func newSettingsAPI(t *testing.T, h HistorySource) (*http.ServeMux, *settings.Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	m, err := settings.NewManager(st, settings.Defaults(config.Load()))
	require.NoError(t, err)
	api := NewAPI(fakeSource{}, h)
	api.SetSettings(m)
	mux := http.NewServeMux()
	api.Register(mux)
	return mux, m
}

func do(mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func isEnglishMessage(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return false
		}
	}
	return true
}

type settingsResp struct {
	Settings settings.Settings `json:"settings"`
	EnvOnly  []string          `json:"env_only"`
}

func TestGetSettings_EmptyDBMatchesEnv(t *testing.T) {
	t.Setenv("RETENTION", "168h")
	t.Setenv("SAMPLE_INTERVAL", "5s")
	t.Setenv("PROCESS_COUNT", "30")
	t.Setenv("GPU_AGENTS", "http://10.0.0.5:9101")
	t.Setenv("ENERGY_PRICE", "6.5")
	mux, _ := newSettingsAPI(t, fakeHist{})

	rec := do(mux, http.MethodGet, "/api/settings", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var got settingsResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, 7, got.Settings.RawRetentionDays)
	require.Equal(t, 183, got.Settings.RollupRetentionDays)
	require.Equal(t, 5, got.Settings.SampleIntervalSec)
	require.Equal(t, 30, got.Settings.ProcessCount)
	require.Equal(t, []string{"http://10.0.0.5:9101"}, got.Settings.GPUAgents)
	require.InDelta(t, 6.5, got.Settings.Energy.PriceDay, 1e-9)
	require.Equal(t, []string{"ADDR", "SYS_PATH", "HOST_PROC", "HOST_SYS", "HOST_ROOT", "DB_PATH", "TRUSTED_PROXIES"}, got.EnvOnly)
}

func TestPutSettings_InvalidReturns400AndKeepsSaved(t *testing.T) {
	cases := []struct {
		name, patch, field string
	}{
		{"zero days", `"raw_retention_days":0`, "raw_retention_days"},
		{"rollup shorter than raw", `"raw_retention_days":30,"rollup_retention_days":10`, "rollup_retention_days"},
		{"zero interval", `"sample_interval_sec":0`, "sample_interval_sec"},
		{"agent without http", `"gpu_agents":["10.0.0.5:9101"]`, "gpu_agents"},
		{"unknown timezone", `"timezone":"Mars/Olympus"`, "timezone"},
		{"unknown currency", `"energy":{"currency":"GBP"}`, "energy.currency"},
		{"letters instead of number", `"raw_retention_days":"abc"`, "raw_retention_days"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux, m := newSettingsAPI(t, fakeHist{})
			before := m.Get()

			rec := do(mux, http.MethodPut, "/api/settings", "{"+tc.patch+"}")
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body struct {
				Errors []settings.FieldError `json:"errors"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.NotEmpty(t, body.Errors)
			found := false
			for _, e := range body.Errors {
				require.True(t, isEnglishMessage(e.Message), e.Message)
				found = found || e.Field == tc.field
			}
			require.True(t, found, "no error for field %s: %+v", tc.field, body.Errors)
			require.Equal(t, before, m.Get())
		})
	}
}

func TestPutSettings_ValidIsAppliedAndReturned(t *testing.T) {
	mux, m := newSettingsAPI(t, fakeHist{})
	cur := m.Get()
	cur.SampleIntervalSec = 7
	cur.RawRetentionDays = 14
	cur.RollupRetentionDays = 365
	cur.GPUAgents = []string{"http://192.168.122.50:9101"}
	cur.Timezone = "Asia/Tokyo"
	body, err := json.Marshal(cur)
	require.NoError(t, err)

	rec := do(mux, http.MethodPut, "/api/settings", string(body))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got settings.Settings
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, 7, got.SampleIntervalSec)
	require.Equal(t, 7, m.Get().SampleIntervalSec)
	require.Equal(t, 365, m.Get().RollupRetentionDays)
	require.Equal(t, "Asia/Tokyo", m.Get().Timezone)
}

func TestPutSettings_PartialBodyKeepsOtherFields(t *testing.T) {
	mux, m := newSettingsAPI(t, fakeHist{})
	cur := m.Get()
	cur.Energy.Currency = "EUR"
	_, err := m.Update(cur)
	require.NoError(t, err)

	rec := do(mux, http.MethodPut, "/api/settings", `{"process_count":50}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 50, m.Get().ProcessCount)
	require.Equal(t, "EUR", m.Get().Energy.Currency)
}

type recHist struct {
	from, to  time.Time
	maxPoints int
	calls     int
}

func (h *recHist) History(from, to time.Time, maxPoints int) ([]store.Point, error) {
	h.from, h.to, h.maxPoints = from, to, maxPoints
	h.calls++
	return []store.Point{}, nil
}

func TestHistory_FromToPeriod(t *testing.T) {
	h := &recHist{}
	mux, _ := newSettingsAPI(t, h)
	from := time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Second)
	to := from.Add(48 * time.Hour)
	q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}}

	rec := do(mux, http.MethodGet, "/api/metrics/history?"+q.Encode(), "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.True(t, from.Equal(h.from), "from %v != %v", h.from, from)
	require.True(t, to.Equal(h.to))
	require.Equal(t, 600, h.maxPoints)
}

func TestHistory_FromToAcceptsBrowserISOWithMillis(t *testing.T) {
	h := &recHist{}
	mux, _ := newSettingsAPI(t, h)
	from := time.Now().Add(-2 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	to := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	rec := do(mux, http.MethodGet, "/api/metrics/history?from="+from+"&to="+to, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestHistory_BadPeriodReturns400InEnglish(t *testing.T) {
	now := time.Now()
	f := func(t time.Time) string { return url.QueryEscape(t.Format(time.RFC3339)) }
	cases := map[string]string{
		"from after to":        "from=" + f(now) + "&to=" + f(now.Add(-time.Hour)),
		"from equals to":       "from=" + f(now) + "&to=" + f(now),
		"longer than retained": "from=" + f(now.Add(-200*24*time.Hour)) + "&to=" + f(now),
		"before retained":      "from=" + f(now.Add(-400*24*time.Hour)) + "&to=" + f(now.Add(-399*24*time.Hour)),
		"garbage":              "from=yesterday&to=" + f(now),
		"only from":            "from=" + f(now.Add(-time.Hour)),
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			h := &recHist{}
			mux, _ := newSettingsAPI(t, h)
			rec := do(mux, http.MethodGet, "/api/metrics/history?"+q, "")
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body map[string]string
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.True(t, isEnglishMessage(body["error"]), body["error"])
			require.Equal(t, 0, h.calls)
		})
	}
}

func TestHistory_RangeStillWorks(t *testing.T) {
	h := &recHist{}
	mux, _ := newSettingsAPI(t, h)
	rec := do(mux, http.MethodGet, "/api/metrics/history?range=24h", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.InDelta(t, (24 * time.Hour).Seconds(), h.to.Sub(h.from).Seconds(), 1)
}
