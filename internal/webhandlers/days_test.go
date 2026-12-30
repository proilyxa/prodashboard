package webhandlers

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type daysResp struct {
	Days   []string `json:"days"`
	Oldest *string  `json:"oldest"`
	Newest *string  `json:"newest"`
}

func newDaysAPI(t *testing.T, tz string) (*http.ServeMux, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	m, err := settings.NewManager(st, settings.Defaults(config.Load()))
	require.NoError(t, err)
	s := m.Get()
	s.Timezone = tz
	fe, err := m.Update(s)
	require.NoError(t, err)
	require.Empty(t, fe)
	api := NewAPI(fakeSource{}, st)
	api.SetSettings(m)
	mux := http.NewServeMux()
	api.Register(mux)
	return mux, st
}

func snapAt(ts time.Time) metrics.Snapshot {
	return metrics.Snapshot{Time: ts, CPU: &metrics.CPU{UsagePercent: 5}, Mem: &metrics.Mem{UsedPercent: 20}}
}

func TestDays_LocalDatesInSettingsTimezone(t *testing.T) {
	seed := func(st *store.Store) {
		require.NoError(t, st.Insert(snapAt(time.Date(2026, 10, 20, 12, 0, 10, 0, time.UTC))))
		require.NoError(t, st.Rollup(time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)))
		require.NoError(t, st.PruneTiers(time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC), time.Time{}, time.Time{}))
		require.NoError(t, st.Insert(snapAt(time.Date(2026, 10, 22, 23, 30, 0, 0, time.UTC))))
	}
	cases := map[string]struct {
		days           []string
		oldest, newest string
	}{
		"UTC":           {[]string{"2026-10-20", "2026-10-22"}, "2026-10-20", "2026-10-22"},
		"Europe/Moscow": {[]string{"2026-10-20", "2026-10-23"}, "2026-10-20", "2026-10-23"},
	}
	for tz, want := range cases {
		t.Run(tz, func(t *testing.T) {
			mux, st := newDaysAPI(t, tz)
			seed(st)
			rec := do(mux, http.MethodGet, "/api/metrics/days?from=2026-10-01&to=2026-10-31", "")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var got daysResp
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			require.Equal(t, want.days, got.Days)
			require.NotNil(t, got.Oldest)
			require.NotNil(t, got.Newest)
			require.Equal(t, want.oldest, *got.Oldest)
			require.Equal(t, want.newest, *got.Newest)
		})
	}
}

func TestDays_EmptyHistoryGivesEmptyListAndNullBounds(t *testing.T) {
	mux, _ := newDaysAPI(t, "UTC")
	rec := do(mux, http.MethodGet, "/api/metrics/days?from=2026-10-01&to=2026-10-31", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"days":[],"oldest":null,"newest":null}`, rec.Body.String())
}

func TestDays_BadDatesReturn400InEnglish(t *testing.T) {
	cases := map[string]string{
		"missing":      "",
		"only from":    "from=2026-10-01",
		"garbage":      "from=yesterday&to=2026-10-31",
		"rfc3339":      "from=2026-10-01T00:00:00Z&to=2026-10-31",
		"to before":    "from=2026-10-31&to=2026-10-01",
		"too long":     "from=2024-01-01&to=2026-10-31",
		"bad calendar": "from=2026-02-30&to=2026-03-01",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			mux, _ := newDaysAPI(t, "UTC")
			rec := do(mux, http.MethodGet, "/api/metrics/days?"+q, "")
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body map[string]string
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.True(t, isEnglishMessage(body["error"]), body["error"])
		})
	}
}
