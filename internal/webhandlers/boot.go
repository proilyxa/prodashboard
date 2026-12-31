package webhandlers

import (
	"log"
	"time"

	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/metrics"
	"github.com/proilyxa/prodashboard/internal/settings"
)

type Boot struct {
	Version  string             `json:"version"`
	Settings *settings.Settings `json:"settings"`
	Snapshot *metrics.Snapshot  `json:"snapshot"`
	Energy   *BootEnergy        `json:"energy"`
	Cores    []string           `json:"cores"`
}

type CoreTypesSource interface {
	CoreTypes() []string
}

func (a *API) SetCoreTypes(s CoreTypesSource) { a.coreTypes = s }

type BootEnergy struct {
	Today     energy.Totals `json:"today"`
	ThisMonth energy.Totals `json:"this_month"`
	Currency  string        `json:"currency"`
	HasTariff bool          `json:"has_tariff"`
}

func (a *API) Boot(now time.Time) Boot {
	b := Boot{Version: a.about.Version}
	if a.settings != nil {
		s := a.settings.Get()
		b.Settings = &s
	}
	if snap := a.metrics.Current(); !snap.Time.IsZero() {
		b.Snapshot = &snap
	}
	if a.coreTypes != nil {
		b.Cores = a.coreTypes.CoreTypes()
	}
	if a.energy != nil {
		sum, err := a.energy.Summary(now)
		if err != nil {
			log.Printf("boot energy: %v", err)
			return b
		}
		b.Energy = &BootEnergy{Today: sum.Today, ThisMonth: sum.ThisMonth}
		if b.Settings != nil {
			b.Energy.Currency, b.Energy.HasTariff = b.Settings.Energy.Currency, energy.HasTariff(b.Settings.Energy)
		}
	}
	return b
}
