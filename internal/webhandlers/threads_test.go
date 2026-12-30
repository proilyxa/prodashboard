package webhandlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

type fakeThreads struct{}

func (fakeThreads) ProcessThreads(_ context.Context, pid int32, start int64) (metrics.ProcessThreads, error) {
	if start != 0 && start != 77 {
		return metrics.ProcessThreads{}, os.ErrNotExist
	}
	switch pid {
	case 42:
		return metrics.ProcessThreads{Total: 9, Threads: []metrics.Thread{{TID: 43, Name: "CPU 0/KVM", CPUPercent: 98}}}, nil
	case 7:
		return metrics.ProcessThreads{}, errors.New("boom")
	}
	return metrics.ProcessThreads{}, os.ErrNotExist
}

func TestProcessThreads(t *testing.T) {
	api := NewAPI(fakeSource{}, fakeHist{})
	mux := http.NewServeMux()
	api.Register(mux)
	get := func(q string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/process/threads"+q, nil))
		return rec
	}
	require.Equal(t, http.StatusServiceUnavailable, get("?pid=42").Code)
	api.SetThreads(fakeThreads{})
	for q, code := range map[string]int{"": 400, "?pid=-1": 400, "?pid=../1": 400, "?pid=99999999999": 400, "?pid=5": 404, "?pid=42&start=x": 400, "?pid=42&start=1": 404, "?pid=42&start=77": 200, "?pid=7": 500} {
		require.Equal(t, code, get(q).Code, q)
	}
	rec := get("?pid=42")
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"total":9,"threads":[{"tid":43,"name":"CPU 0/KVM","cpu_percent":98,"last_cpu":0,"core_type":""}]}`, rec.Body.String())
}
