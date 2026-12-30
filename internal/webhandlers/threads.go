package webhandlers

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

type ThreadsSource interface {
	ProcessThreads(ctx context.Context, pid int32, start int64) (metrics.ProcessThreads, error)
}

func (a *API) SetThreads(s ThreadsSource) { a.threads = s }

func (a *API) handleProcessThreads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pid, err := strconv.ParseInt(q.Get("pid"), 10, 32)
	var start int64
	if s := q.Get("start"); err == nil && s != "" {
		start, err = strconv.ParseInt(s, 10, 64)
	}
	if err != nil || pid <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pid or start"})
		return
	}
	if a.threads == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "threads are not available"})
		return
	}
	res, err := a.threads.ProcessThreads(r.Context(), int32(pid), start)
	switch {
	case r.Context().Err() != nil:
	case errors.Is(err, os.ErrNotExist):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such process"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
