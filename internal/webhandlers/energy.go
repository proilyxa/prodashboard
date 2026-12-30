package webhandlers

import (
	"log"
	"net/http"
	"time"

	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/metrics"
)

type EnergySource interface {
	Summary(now time.Time) (energy.Summary, error)
	Period(from, to time.Time) (energy.Totals, error)
	Months(now time.Time) ([]energy.MonthView, error)
	CounterView() (*metrics.CounterView, error)
	ResetCounter(now time.Time) error
}

func (a *API) SetEnergy(e EnergySource) { a.energy = e }

type energyResponse struct {
	Period    energy.Totals `json:"period"`
	Today     energy.Totals `json:"today"`
	Yesterday energy.Totals `json:"yesterday"`
	ThisMonth energy.Totals `json:"this_month"`
	LastMonth energy.Totals `json:"last_month"`
	Currency  string        `json:"currency"`
	HasTariff bool          `json:"has_tariff"`
}

func (a *API) energyUnavailable(w http.ResponseWriter) bool {
	if a.energy != nil {
		return false
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "energy accounting unavailable"})
	return true
}

func internalError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "energy accounting error"})
}

func (a *API) handleEnergy(w http.ResponseWriter, r *http.Request) {
	if a.energyUnavailable(w) {
		return
	}
	now := time.Now()
	from, to, msg := a.historyPeriod(r, now)
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	period, err := a.energy.Period(from, to)
	if err != nil {
		internalError(w, "energy period", err)
		return
	}
	sum, err := a.energy.Summary(now)
	if err != nil {
		internalError(w, "energy summary", err)
		return
	}
	resp := energyResponse{
		Period: period, Today: sum.Today, Yesterday: sum.Yesterday,
		ThisMonth: sum.ThisMonth, LastMonth: sum.LastMonth,
	}
	if a.settings != nil {
		e := a.settings.Get().Energy
		resp.Currency, resp.HasTariff = e.Currency, energy.HasTariff(e)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleEnergyMonths(w http.ResponseWriter, r *http.Request) {
	if a.energyUnavailable(w) {
		return
	}
	months, err := a.energy.Months(time.Now())
	if err != nil {
		internalError(w, "energy months", err)
		return
	}
	writeJSON(w, http.StatusOK, months)
}

// A cross-site HTML form cannot send X-Requested-With.
func (a *API) handleCounterReset(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Requested-With") == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "X-Requested-With header required"})
		return
	}
	if a.energyUnavailable(w) {
		return
	}
	if err := a.energy.ResetCounter(time.Now()); err != nil {
		internalError(w, "energy counter reset", err)
		return
	}
	view, err := a.energy.CounterView()
	if err != nil {
		internalError(w, "energy counter", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
