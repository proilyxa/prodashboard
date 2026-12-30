package webhandlers

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/proilyxa/prodashboard/internal/update"
)

type Updater interface {
	State() update.State
	Check(ctx context.Context) error
	Start() error
}

func (a *API) SetUpdater(u Updater) { a.updater = u }

func (a *API) handleUpdateState(w http.ResponseWriter, r *http.Request) {
	if a.updater == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "updates unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, a.updater.State())
}

func (a *API) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !a.updateAllowed(w, r) {
		return
	}
	if err := a.updater.Check(r.Context()); err != nil {
		log.Printf("update check: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, a.updater.State())
}

func (a *API) handleUpdateStart(w http.ResponseWriter, r *http.Request) {
	if !a.updateAllowed(w, r) {
		return
	}
	if err := a.updater.Start(); err != nil && !errors.Is(err, update.ErrBusy) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, a.updater.State())
}

func (a *API) updateAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Requested-With") == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "X-Requested-With header required"})
		return false
	}
	if a.updater == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "updates unavailable"})
		return false
	}
	return true
}
