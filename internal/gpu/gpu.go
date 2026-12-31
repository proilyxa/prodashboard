package gpu

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type GPU struct {
	Name           string   `json:"name"`
	Vendor         string   `json:"vendor"`
	Watts          *float64 `json:"watts"`
	TempCelsius    *float64 `json:"temp_celsius"`
	UtilPercent    *float64 `json:"util_percent"`
	MemUsedBytes   *uint64  `json:"mem_used_bytes"`
	MemTotalBytes  *uint64  `json:"mem_total_bytes"`
	FanPercent     *float64 `json:"fan_percent"`
	FanRPM         *float64 `json:"fan_rpm"`
	MemTempCelsius *float64 `json:"mem_temp_celsius"`
	HotspotCelsius *float64 `json:"hotspot_celsius,omitempty"`
	ClockMHz       *float64 `json:"clock_mhz,omitempty"`
	Integrated     bool     `json:"integrated,omitempty"`
	TempFromCPU    bool     `json:"temp_from_cpu,omitempty"`
	// Watts covers the whole AMD APU socket, CPU included; the dashboard drops it to avoid
	// counting the socket twice.
	SocketPower  bool   `json:"socket_power,omitempty"`
	Source       string `json:"source,omitempty"`
	UUID         string `json:"uuid,omitempty"`
	Key          string `json:"key,omitempty"`
	InCPUPackage bool   `json:"-"`
	Driver       string `json:"driver,omitempty"`
	Status       string `json:"status,omitempty"`
	Alias        string `json:"alias,omitempty"`
	Hidden       bool   `json:"hidden,omitempty"`
}

const maxUUIDLen = 64

func (g GPU) CardID() string {
	if len(g.UUID) > maxUUIDLen {
		return ""
	}
	for _, r := range g.UUID {
		if !(r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return ""
		}
	}
	return g.UUID
}

func IsPlaceKey(key string) bool { return strings.Contains(key, "#") }

const (
	AgentOnline     = "online"
	AgentOffline    = "offline"
	AgentConnecting = "connecting"
)

type AgentStatus struct {
	URL      string     `json:"url"`
	State    string     `json:"state"`
	Error    string     `json:"error,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
	Cards    int        `json:"cards"`
	Outdated bool       `json:"outdated,omitempty"`
	AgentUpdate
}

const (
	StatusNoDriver = "no_driver"
	StatusLimited  = "limited"
	StatusNoTool   = "no_tool"
)

func (g GPU) HasMetrics() bool {
	return g.Watts != nil || g.TempCelsius != nil || g.UtilPercent != nil
}

var activeBackend struct {
	mu   sync.Mutex
	name string
}

func noteBackend(name string) {
	activeBackend.mu.Lock()
	defer activeBackend.mu.Unlock()
	if activeBackend.name != name {
		activeBackend.name = name
		log.Printf("GPU collection backend: %s", name)
	}
}

type AgentResult struct {
	URL     string
	GPUs    []GPU
	Version int
	Update  AgentUpdate
	Err     string
}

func Poll(ctx context.Context, urls []string, timeout time.Duration) []GPU {
	var all []GPU
	for _, r := range PollAgents(ctx, urls, timeout) {
		all = append(all, r.GPUs...)
	}
	return all
}

func PollAgents(ctx context.Context, urls []string, timeout time.Duration) []AgentResult {
	client := &http.Client{Timeout: timeout}
	results := make([]AgentResult, len(urls))
	var wg sync.WaitGroup
	for i, raw := range urls {
		wg.Add(1)
		go func(i int, raw string) {
			defer wg.Done()
			results[i] = fetchAgent(ctx, client, strings.TrimRight(raw, "/"))
			results[i].URL = raw
		}(i, raw)
	}
	wg.Wait()
	return results
}

func fetchAgent(ctx context.Context, client *http.Client, base string) AgentResult {
	fail := func(why string) AgentResult { return AgentResult{Err: why} }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/gpu", nil)
	if err != nil {
		return fail("invalid address")
	}
	resp, err := client.Do(req)
	if err != nil {
		var ne net.Error
		var dns *net.DNSError
		switch {
		case errors.As(err, &dns):
			return fail("host not found")
		case errors.As(err, &ne) && ne.Timeout():
			return fail("no response")
		case errors.Is(err, syscall.ECONNREFUSED):
			return fail("connection refused")
		}
		return fail("unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return fail("starting")
	}
	if resp.StatusCode != http.StatusOK {
		return fail("HTTP " + strconv.Itoa(resp.StatusCode))
	}
	var gs []GPU
	if err := json.NewDecoder(resp.Body).Decode(&gs); err != nil {
		return fail("unexpected reply")
	}
	host := hostOf(base)
	for j := range gs {
		if gs[j].Source == "" {
			gs[j].Source = host
		}
		gs[j].Key = gs[j].Source + "#" + strconv.Itoa(j)
	}
	version, err := strconv.Atoi(resp.Header.Get(agentVersionHeader))
	if err != nil {
		version = 1
	}
	res := AgentResult{GPUs: gs, Version: version}
	if redirected := resp.Request.Response != nil; !redirected {
		res.Update = parseAgentUpdate(resp.Header)
	}
	return res
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func parseFloatPtr(s string) *float64 {
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

func parseMiBPtr(s string) *uint64 {
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	b := uint64(v * 1024 * 1024)
	return &b
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
