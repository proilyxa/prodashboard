package webhandlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/proilyxa/prodashboard/internal/settings"
)

var EnvOnly = []string{"ADDR", "SYS_PATH", "HOST_PROC", "HOST_SYS", "HOST_ROOT", "DB_PATH", "TRUSTED_PROXIES"}

const maxSettingsBody = 64 << 10

func (a *API) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if a.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "settings unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": a.settings.Get(), "env_only": EnvOnly})
}

func (a *API) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if a.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "settings unavailable"})
		return
	}
	next := a.settings.Get()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxSettingsBody))
	if err := dec.Decode(&next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"errors": []settings.FieldError{decodeFieldError(err)}})
		return
	}
	errs, err := a.settings.Update(next)
	if err != nil {
		log.Printf("settings: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save settings"})
		return
	}
	if len(errs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"errors": errs})
		return
	}
	writeJSON(w, http.StatusOK, a.settings.Get())
}

func decodeFieldError(err error) settings.FieldError {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		msg := "Invalid value type"
		switch typeErr.Type.Kind().String() {
		case "int", "int64", "float64":
			msg = "Number expected"
		case "string":
			msg = "String expected"
		case "bool":
			msg = "Yes/no expected"
		case "slice":
			msg = "List expected"
		}
		return settings.FieldError{Field: strings.ToLower(typeErr.Field), Message: msg}
	}
	return settings.FieldError{Field: "", Message: "Malformed JSON"}
}
