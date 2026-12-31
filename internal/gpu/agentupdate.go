package gpu

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	AgentUpdateReady  = "ready"
	AgentUpdateBusy   = "busy"
	AgentUpdateFailed = "failed"
	AgentUpdateManual = "manual"

	agentUpdateHeader  = "X-GPU-Agent-Update"
	agentUpdateTimeout = 10 * time.Second
	maxAgentText       = 200
)

type AgentUpdate struct {
	Build       string `json:"build,omitempty"`
	Update      string `json:"update,omitempty"`
	UpdateError string `json:"update_error,omitempty"`
}

func (u AgentUpdate) CanUpdate() bool {
	return u.Update == AgentUpdateReady || u.Update == AgentUpdateBusy || u.Update == AgentUpdateFailed
}

func (u AgentUpdate) WriteHeader(h http.Header) {
	if data, err := json.Marshal(u); err == nil {
		h.Set(agentUpdateHeader, string(data))
	}
}

func parseAgentUpdate(h http.Header) AgentUpdate {
	var u AgentUpdate
	if json.Unmarshal([]byte(h.Get(agentUpdateHeader)), &u) != nil {
		return AgentUpdate{}
	}
	u.Build, u.Update, u.UpdateError = clip(u.Build), clip(u.Update), clip(u.UpdateError)
	return u
}

func clip(s string) string {
	if r := []rune(s); len(r) > maxAgentText {
		return string(r[:maxAgentText]) + "…"
	}
	return s
}

func RequestAgentUpdate(ctx context.Context, base string) error {
	ctx, cancel := context.WithTimeout(ctx, agentUpdateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/update", nil)
	if err != nil {
		return errors.New("invalid address")
	}
	req.Header.Set("X-Requested-With", "prodashboard")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("the agent does not answer")
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return errors.New("this agent cannot update itself, install the new version by hand")
	}
	return nil
}
