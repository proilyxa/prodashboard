package webhandlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type fakeVMs struct {
	calls int
	err   error
}

func (f *fakeVMs) VMs(context.Context) (metrics.VMReport, error) {
	f.calls++
	return metrics.VMReport{Cores: []metrics.HostCore{{ID: 8, Type: "P"}}, VMs: []metrics.VM{}}, f.err
}

type vmSettings struct{ on bool }

func (s *vmSettings) Get() settings.Settings { return settings.Settings{VMTab: s.on} }
func (s *vmSettings) Update(settings.Settings) ([]settings.FieldError, error) {
	return nil, nil
}

func TestVMsOnlyWhenEnabled(t *testing.T) {
	src, set := &fakeVMs{}, &vmSettings{}
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/vms", nil))
		return rec
	}
	require.Equal(t, http.StatusNotFound, get().Code)
	api.SetVMs(src)
	api.SetSettings(set)
	require.Equal(t, http.StatusNotFound, get().Code)
	require.Zero(t, src.calls)

	set.on = true
	rec := get()
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"cores":[{"id":8,"type":"P"}],"vms":[]}`, rec.Body.String())
	require.Equal(t, 1, src.calls)

	src.err = errors.New("boom")
	require.Equal(t, http.StatusInternalServerError, get().Code)
}
