package collector

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/settings"
)

const agentGrace = 30 * time.Second

type agentLinks map[string]*agentLink

type agentLink struct {
	since time.Time
	seen  bool
	cards int
	old   bool
	upd   gpu.AgentUpdate
}

func (l agentLinks) update(results []gpu.AgentResult, now time.Time) []gpu.AgentStatus {
	out := make([]gpu.AgentStatus, 0, len(results))
	keep := map[string]bool{}
	for _, r := range results {
		keep[r.URL] = true
		a := l[r.URL]
		if a == nil {
			a = &agentLink{since: now}
			l[r.URL] = a
		}
		if r.Err == "" {
			a.since, a.seen, a.cards = now, true, len(r.GPUs)
			a.old, a.upd = r.Version < gpu.AgentVersion, r.Update
		}
		st := gpu.AgentStatus{URL: r.URL, State: gpu.AgentOnline, Cards: a.cards, Outdated: a.old, AgentUpdate: a.upd}
		if a.seen {
			t := a.since
			st.LastSeen = &t
		}
		if r.Err != "" {
			switch {
			case now.Sub(a.since) >= agentGrace:
				st.State, st.Error = gpu.AgentOffline, r.Err
			case !a.seen:
				st.State = gpu.AgentConnecting
			}
		}
		out = append(out, st)
	}
	for url := range l {
		if !keep[url] {
			delete(l, url)
		}
	}
	return out
}

var ErrAgentCannotUpdate = errors.New("no agent that can update itself answers at this address")

func (c *Collector) UpdateGPUAgent(ctx context.Context, url string) error {
	ready := slices.ContainsFunc(c.currentAgents(), func(a gpu.AgentStatus) bool {
		return a.URL == url && a.State == gpu.AgentOnline && a.CanUpdate()
	})
	if !ready || !slices.Contains(c.settings.Get().GPUAgents, url) {
		return ErrAgentCannotUpdate
	}
	return gpu.RequestAgentUpdate(ctx, url)
}

func (c *Collector) currentAgents() []gpu.AgentStatus {
	c.gpuMu.RLock()
	defer c.gpuMu.RUnlock()
	return c.agentCache
}

func applyCardSettings(gpus []gpu.GPU, cards map[string]settings.GPUCard) []gpu.GPU {
	if len(cards) == 0 {
		return gpus
	}
	out := slices.Clone(gpus)
	for i := range out {
		s := cards[out[i].Key]
		out[i].Alias, out[i].Hidden = s.Alias, s.Hidden
	}
	return out
}
