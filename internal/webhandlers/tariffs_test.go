package webhandlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type fakeTariffs struct {
	list    []store.Tariff
	deleted []int64
	hours   int
}

func (f *fakeTariffs) Tariffs() ([]store.Tariff, error) { return f.list, nil }

func (f *fakeTariffs) DeleteTariff(id int64, now time.Time) (int, error) {
	for i, t := range f.list {
		if t.ID != id {
			continue
		}
		if len(f.list) == 1 {
			return 0, store.ErrLastTariff
		}
		f.list = append(f.list[:i:i], f.list[i+1:]...)
		f.deleted = append(f.deleted, id)
		return f.hours, nil
	}
	return 0, store.ErrTariffNotFound
}

func threeTariffs() *fakeTariffs {
	at := func(d int) time.Time { return time.Date(2026, 10, d, 9, 0, 0, 0, time.UTC) }
	return &fakeTariffs{hours: 17, list: []store.Tariff{
		{ID: 3, EnteredAt: at(20), Tariff: settings.Tariff{Currency: "EUR", PriceDay: 0.3}},
		{ID: 2, EnteredAt: at(10), Tariff: settings.Tariff{Currency: "RUB", PriceDay: 6, TwoZone: true, PriceNight: 3, NightStart: "23:00", NightEnd: "07:00"}},
		{ID: 1, EnteredAt: at(1), Tariff: settings.Tariff{Currency: "RUB", PriceDay: 5}},
	}}
}

func newTariffAPI(t *testing.T, f *fakeTariffs) *http.ServeMux {
	t.Helper()
	_, m := newSettingsAPI(t, &recHist{})
	api := NewAPI(fakeSource{}, &recHist{})
	api.SetSettings(m)
	api.SetTariffs(f)
	out := http.NewServeMux()
	api.Register(out)
	return out
}

type tariffItem struct {
	ID         int64     `json:"id"`
	EnteredAt  time.Time `json:"entered_at"`
	Currency   string    `json:"currency"`
	PriceDay   float64   `json:"price_day"`
	TwoZone    bool      `json:"two_zone"`
	PriceNight float64   `json:"price_night"`
	NightStart string    `json:"night_start"`
	NightEnd   string    `json:"night_end"`
	Current    bool      `json:"current"`
	Initial    bool      `json:"initial"`
}

func TestTariffs_GetNewestFirstWithFlags(t *testing.T) {
	mux := newTariffAPI(t, threeTariffs())
	rec := do(mux, http.MethodGet, "/api/tariffs", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var got []tariffItem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got, 3)
	require.Equal(t, []int64{3, 2, 1}, []int64{got[0].ID, got[1].ID, got[2].ID})
	require.True(t, got[0].Current)
	require.False(t, got[0].Initial)
	require.False(t, got[1].Current || got[1].Initial)
	require.True(t, got[2].Initial)
	require.False(t, got[2].Current)
	require.Equal(t, "RUB", got[1].Currency)
	require.True(t, got[1].TwoZone)
	require.Equal(t, 3.0, got[1].PriceNight)
	require.Equal(t, "07:00", got[1].NightEnd)
	require.True(t, got[0].EnteredAt.Equal(time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)))
}

func deleteTariff(mux *http.ServeMux, id string, withHeader bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, "/api/tariffs/"+id, nil)
	if withHeader {
		req.Header.Set("X-Requested-With", "fetch")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestTariffs_DeleteStatuses(t *testing.T) {
	f := threeTariffs()
	mux := newTariffAPI(t, f)

	require.Equal(t, http.StatusForbidden, deleteTariff(mux, "2", false).Code)
	require.Empty(t, f.deleted)
	require.Equal(t, http.StatusNotFound, deleteTariff(mux, "99", true).Code)
	require.Equal(t, http.StatusBadRequest, deleteTariff(mux, "abc", true).Code)

	rec := deleteTariff(mux, "2", true)
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		RecalculatedHours int               `json:"recalculated_hours"`
		Tariffs           []tariffItem      `json:"tariffs"`
		Settings          settings.Settings `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, 17, body.RecalculatedHours)
	require.Len(t, body.Tariffs, 2)
	require.True(t, body.Tariffs[0].Current)
	require.True(t, body.Tariffs[1].Initial)
	require.NotEmpty(t, body.Settings.Timezone)
	require.Equal(t, []int64{2}, f.deleted)

	require.Equal(t, http.StatusOK, deleteTariff(mux, "3", true).Code)
	rec = deleteTariff(mux, "1", true)
	require.Equal(t, http.StatusConflict, rec.Code)
	var e map[string]string
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &e))
	require.True(t, isEnglishMessage(e["error"]))
}

func TestTariffs_NotConfiguredIs503(t *testing.T) {
	api := NewAPI(fakeSource{}, &recHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	require.Equal(t, http.StatusServiceUnavailable, do(mux, http.MethodGet, "/api/tariffs", "").Code)
	require.Equal(t, http.StatusServiceUnavailable, deleteTariff(mux, "1", true).Code)
}
