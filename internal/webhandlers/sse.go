package webhandlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const eventTimeout = 15 * time.Second

func (a *API) handleStream(w http.ResponseWriter, r *http.Request) {
	ch, unsubscribe := a.metrics.Subscribe()
	defer unsubscribe()
	streamEvents(w, r, ch, a.metrics.Current())
}

func (a *API) handleCPUStream(w http.ResponseWriter, r *http.Request) {
	ch, unsubscribe := a.metrics.SubscribeCores()
	defer unsubscribe()
	streamEvents(w, r, ch)
}

func (a *API) handleProcessStream(w http.ResponseWriter, r *http.Request) {
	ch, unsubscribe := a.metrics.SubscribeProcesses()
	defer unsubscribe()
	streamEvents(w, r, ch)
}

func streamEvents[T any](w http.ResponseWriter, r *http.Request, events <-chan T, first ...T) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")

	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()
	for _, v := range first {
		if writeEvent(w, rc, v) != nil {
			return
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case v, ok := <-events:
			if !ok || writeEvent(w, rc, v) != nil {
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, rc *http.ResponseController, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := rc.SetWriteDeadline(time.Now().Add(eventTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	return rc.Flush()
}
