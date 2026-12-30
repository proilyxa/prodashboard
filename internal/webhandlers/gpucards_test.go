package webhandlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/store"
)

type fakeEditor struct {
	calls []string
	err   error
}

func (f *fakeEditor) MergeGPUCard(key, into string) error {
	f.calls = append(f.calls, "merge "+key+" "+into)
	return f.err
}

func (f *fakeEditor) RemoveGPUCard(key string) error {
	f.calls = append(f.calls, "remove "+key)
	return f.err
}

type cardList []store.GPUCard

func (l cardList) GPUCards() ([]store.GPUCard, error) { return l, nil }

func TestEditGPUCards(t *testing.T) {
	ed := &fakeEditor{}
	api := NewAPI(fakeSource{}, &recHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	call := func(method, path, body string, header bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if header {
			req.Header.Set("X-Requested-With", "fetch")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	const card = "/api/gpu/cards/192.168.0.10%3A9101%230"
	require.Equal(t, http.StatusServiceUnavailable, call("DELETE", card, "", true).Code)
	api.SetGPUCardEditor(ed)
	api.SetGPUCards(cardList{{Key: "GPU-1", Name: "RTX"}})

	require.Equal(t, http.StatusForbidden, call("DELETE", card, "", false).Code)
	require.Equal(t, http.StatusForbidden, call("POST", card+"/merge", `{"into":"GPU-1"}`, false).Code)
	require.Equal(t, http.StatusBadRequest, call("POST", card+"/merge", `nope`, true).Code)
	require.Empty(t, ed.calls)

	rec := call("DELETE", card, "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"key":"GPU-1"`)
	require.Contains(t, rec.Body.String(), `"gpu_cards":{}`)
	require.Equal(t, http.StatusOK, call("POST", card+"/merge", `{"into":"GPU-1"}`, true).Code)
	require.Equal(t, []string{"remove 192.168.0.10:9101#0", "merge 192.168.0.10:9101#0 GPU-1"}, ed.calls)

	for err, code := range map[error]int{store.ErrGPUCardNotFound: 404, store.ErrGPUCardOnline: 409, store.ErrGPUCardsDiffer: 409, errors.New("disk"): 500} {
		ed.err = err
		require.Equal(t, code, call("DELETE", card, "", true).Code)
	}
}
