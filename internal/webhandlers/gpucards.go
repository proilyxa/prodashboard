package webhandlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
)

type GPUCardsSource interface {
	GPUCards() ([]store.GPUCard, error)
}

func (a *API) SetGPUCards(s GPUCardsSource) { a.gpuCards = s }

func (a *API) handleGPUCards(w http.ResponseWriter, r *http.Request) {
	if a.gpuCards == nil {
		writeJSON(w, http.StatusOK, []store.GPUCard{})
		return
	}
	cards, err := a.gpuCards.GPUCards()
	if err != nil {
		internalError(w, "gpu cards", err)
		return
	}
	writeJSON(w, http.StatusOK, cards)
}

type GPUCardEditor interface {
	MergeGPUCard(key, into string) error
	RemoveGPUCard(key string) error
}

func (a *API) SetGPUCardEditor(e GPUCardEditor) { a.cardEditor = e }

func (a *API) handleMergeGPUCard(w http.ResponseWriter, r *http.Request) {
	a.editGPUCard(w, r, func() error {
		var body struct {
			Into string `json:"into"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxSettingsBody)).Decode(&body); err != nil {
			return errBadBody
		}
		return a.cardEditor.MergeGPUCard(r.PathValue("key"), body.Into)
	})
}

func (a *API) handleDeleteGPUCard(w http.ResponseWriter, r *http.Request) {
	a.editGPUCard(w, r, func() error { return a.cardEditor.RemoveGPUCard(r.PathValue("key")) })
}

var errBadBody = errors.New("bad request body")

func (a *API) editGPUCard(w http.ResponseWriter, r *http.Request, edit func() error) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]string{"error": msg}) }
	if r.Header.Get("X-Requested-With") == "" {
		fail(http.StatusForbidden, "X-Requested-With header required")
		return
	}
	if a.cardEditor == nil || a.gpuCards == nil {
		fail(http.StatusServiceUnavailable, "GPU cards unavailable")
		return
	}
	err := edit()
	switch {
	case errors.Is(err, errBadBody):
		fail(http.StatusBadRequest, "Invalid request")
		return
	case errors.Is(err, store.ErrGPUCardNotFound):
		fail(http.StatusNotFound, "Card not found: reload the page")
		return
	case errors.Is(err, store.ErrGPUCardOnline):
		fail(http.StatusConflict, "The card is connected: only a disconnected card can be removed")
		return
	case errors.Is(err, store.ErrGPUCardsDiffer):
		fail(http.StatusConflict, "Only cards with the same name can be merged")
		return
	case err != nil:
		internalError(w, "edit gpu card", err)
		return
	}
	cards, err := a.gpuCards.GPUCards()
	if err != nil {
		internalError(w, "gpu cards", err)
		return
	}
	prefs := map[string]settings.GPUCard{}
	if a.settings != nil {
		prefs = a.settings.Get().GPUCards
	}
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards, "gpu_cards": prefs})
}
