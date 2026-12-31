package webhandlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type MetricsSource interface {
	Current() metrics.Snapshot
	Subscribe() (<-chan metrics.Snapshot, func())
	SubscribeCores() (<-chan []metrics.Core, func())
	SubscribeProcesses() (<-chan []metrics.Process, func())
}

type HistorySource interface {
	History(from, to time.Time, maxPoints int) ([]store.Point, error)
}

type SettingsSource interface {
	Get() settings.Settings
	Update(s settings.Settings) ([]settings.FieldError, error)
}

type API struct {
	agents     AgentUpdater
	metrics    MetricsSource
	history    HistorySource
	settings   SettingsSource
	gpuHistory GPUHistorySource
	energy     EnergySource
	tariffs    TariffSource
	days       DaysSource
	gpuCards   GPUCardsSource
	cardEditor GPUCardEditor
	coreTypes  CoreTypesSource
	threads    ThreadsSource
	vms        VMsSource
	about      About
	updater    Updater
	sysPath    string
}

func NewAPI(m MetricsSource, h HistorySource) *API {
	a := &API{metrics: m, history: h}
	if g, ok := h.(GPUHistorySource); ok {
		a.gpuHistory = g
	}
	if d, ok := h.(DaysSource); ok {
		a.days = d
	}
	if c, ok := h.(GPUCardsSource); ok {
		a.gpuCards = c
	}
	return a
}

func (a *API) SetSysPath(p string) { a.sysPath = p }

type GPUHistorySource interface {
	GPUHistory(from, to time.Time, maxPoints int) ([]store.GPUSeries, error)
}

func (a *API) SetGPUHistory(g GPUHistorySource) { a.gpuHistory = g }

func (a *API) SetSettings(s SettingsSource) { a.settings = s }

func (a *API) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/metrics/current", a.handleCurrent)
	mux.HandleFunc("GET /api/metrics/history", a.handleHistory)
	mux.HandleFunc("GET /api/metrics/days", a.handleDays)
	mux.HandleFunc("GET /api/gpu/history", a.handleGPUHistory)
	mux.HandleFunc("GET /api/gpu/cards", a.handleGPUCards)
	mux.HandleFunc("POST /api/gpu/cards/{key}/merge", a.handleMergeGPUCard)
	mux.HandleFunc("DELETE /api/gpu/cards/{key}", a.handleDeleteGPUCard)
	mux.HandleFunc("POST /api/gpu/agents/update", a.handleAgentUpdate)
	mux.HandleFunc("GET /api/about", a.handleAbout)
	mux.HandleFunc("GET /api/update", a.handleUpdateState)
	mux.HandleFunc("POST /api/update/check", a.handleUpdateCheck)
	mux.HandleFunc("POST /api/update", a.handleUpdateStart)
	mux.HandleFunc("GET /api/stream", a.handleStream)
	mux.HandleFunc("GET /api/stream/cpu", a.handleCPUStream)
	mux.HandleFunc("GET /api/stream/processes", a.handleProcessStream)
	mux.HandleFunc("GET /api/process/threads", a.handleProcessThreads)
	mux.HandleFunc("GET /api/vms", a.handleVMs)
	mux.HandleFunc("GET /api/disk", a.handleDisk)
	mux.HandleFunc("GET /api/energy", a.handleEnergy)
	mux.HandleFunc("GET /api/energy/months", a.handleEnergyMonths)
	mux.HandleFunc("POST /api/energy/counter/reset", a.handleCounterReset)
	mux.HandleFunc("GET /api/tariffs", a.handleTariffs)
	mux.HandleFunc("DELETE /api/tariffs/{id}", a.handleDeleteTariff)
	mux.HandleFunc("GET /api/settings", a.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", a.handlePutSettings)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

func (a *API) handleCurrent(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.metrics.Current())
}

var deviceRe = regexp.MustCompile(`^/dev/[a-z0-9]+$`)

func (a *API) handleDisk(w http.ResponseWriter, r *http.Request) {
	device := r.URL.Query().Get("device")
	if !deviceRe.MatchString(device) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid device"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	detail, ok := metrics.CollectDiskDetail(ctx, a.sysPath, device)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no SMART data"})
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

const historyMaxPoints = 600

func (a *API) handleHistory(w http.ResponseWriter, r *http.Request) {
	from, to, msg := a.historyPeriod(r, time.Now())
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	points, err := a.history.History(from, to, historyMaxPoints)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, points)
}

func (a *API) handleGPUHistory(w http.ResponseWriter, r *http.Request) {
	from, to, msg := a.historyPeriod(r, time.Now())
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	if a.gpuHistory == nil {
		writeJSON(w, http.StatusOK, []store.GPUSeries{})
		return
	}
	series, err := a.gpuHistory.GPUHistory(from, to, historyMaxPoints)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if series == nil {
		series = []store.GPUSeries{}
	}
	writeJSON(w, http.StatusOK, series)
}

func (a *API) historyPeriod(r *http.Request, now time.Time) (from, to time.Time, msg string) {
	q := r.URL.Query()
	fromS, toS := q.Get("from"), q.Get("to")
	if fromS == "" && toS == "" {
		rng := q.Get("range")
		if rng == "" {
			rng = "1h"
		}
		return now.Add(-rangeToDuration(rng)), now, ""
	}
	if fromS == "" || toS == "" {
		return from, to, "Specify both the start and the end of the period"
	}
	var err error
	if from, err = time.Parse(time.RFC3339, fromS); err != nil {
		return from, to, "Invalid period start date"
	}
	if to, err = time.Parse(time.RFC3339, toS); err != nil {
		return from, to, "Invalid period end date"
	}
	if !from.Before(to) {
		return from, to, "Period start must be before its end"
	}
	days := a.retainedDays()
	limit := time.Duration(days+1) * 24 * time.Hour
	if to.Sub(from) > limit {
		return from, to, fmt.Sprintf("Period is longer than the retained history (%d days)", days)
	}
	if from.Before(now.Add(-limit)) {
		return from, to, fmt.Sprintf("Period starts before the retained history (%d days)", days)
	}
	return from, to, ""
}

func (a *API) retainedDays() int {
	if a.settings == nil {
		return 183
	}
	return a.settings.Get().RollupRetentionDays
}

func rangeToDuration(s string) time.Duration {
	switch s {
	case "1h":
		return time.Hour
	case "6h":
		return 6 * time.Hour
	case "24h", "1d":
		return 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	default:
		return time.Hour
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
