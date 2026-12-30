package webhandlers

import (
	"context"
	"net/http"

	"github.com/proilyxa/prodashboard/internal/metrics"
)

type VMsSource interface {
	VMs(ctx context.Context) (metrics.VMReport, error)
}

func (a *API) SetVMs(s VMsSource) { a.vms = s }

func (a *API) handleVMs(w http.ResponseWriter, r *http.Request) {
	if a.vms == nil || a.settings == nil || !a.settings.Get().VMTab {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "the VMs tab is turned off in Settings"})
		return
	}
	report, err := a.vms.VMs(r.Context())
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report)
}
