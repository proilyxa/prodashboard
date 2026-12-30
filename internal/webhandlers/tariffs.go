package webhandlers

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/proilyxa/prodashboard/internal/store"
)

type TariffSource interface {
	Tariffs() ([]store.Tariff, error)
	DeleteTariff(id int64, now time.Time) (hours int, err error)
}

func (a *API) SetTariffs(t TariffSource) { a.tariffs = t }

type tariffView struct {
	store.Tariff
	Current bool `json:"current"`
	Initial bool `json:"initial"`
}

func (a *API) tariffViews() ([]tariffView, error) {
	list, err := a.tariffs.Tariffs()
	if err != nil {
		return nil, err
	}
	out := make([]tariffView, len(list))
	for i, t := range list {
		out[i] = tariffView{Tariff: t, Current: i == 0, Initial: i == len(list)-1}
	}
	return out, nil
}

func (a *API) tariffsUnavailable(w http.ResponseWriter) bool {
	if a.tariffs != nil {
		return false
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "tariff history unavailable"})
	return true
}

func (a *API) handleTariffs(w http.ResponseWriter, r *http.Request) {
	if a.tariffsUnavailable(w) {
		return
	}
	views, err := a.tariffViews()
	if err != nil {
		internalError(w, "tariffs", err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (a *API) handleDeleteTariff(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "X-Requested-With header required"})
		return
	}
	if a.tariffsUnavailable(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid tariff id"})
		return
	}
	hours, err := a.tariffs.DeleteTariff(id, time.Now())
	switch {
	case errors.Is(err, store.ErrTariffNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Tariff not found"})
		return
	case errors.Is(err, store.ErrLastTariff):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "The only tariff cannot be deleted; set the price to 0 instead"})
		return
	case err != nil:
		log.Printf("delete tariff: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete tariff"})
		return
	}
	views, err := a.tariffViews()
	if err != nil {
		internalError(w, "tariffs", err)
		return
	}
	resp := map[string]any{"recalculated_hours": hours, "tariffs": views, "settings": nil}
	if a.settings != nil {
		resp["settings"] = a.settings.Get()
	}
	writeJSON(w, http.StatusOK, resp)
}
