package webhandlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

type AgentUpdater interface {
	UpdateGPUAgent(ctx context.Context, url string) error
}

func (a *API) SetAgentUpdater(u AgentUpdater) { a.agents = u }

func (a *API) handleAgentUpdate(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if r.Header.Get("X-Requested-With") == "" {
		fail(http.StatusForbidden, "X-Requested-With header required")
		return
	}
	if a.agents == nil {
		fail(http.StatusServiceUnavailable, "GPU agents unavailable")
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxSettingsBody)).Decode(&body); err != nil {
		fail(http.StatusBadRequest, "Invalid request")
		return
	}
	if err := a.agents.UpdateGPUAgent(r.Context(), body.URL); err != nil {
		fail(http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
