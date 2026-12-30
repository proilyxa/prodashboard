package webhandlers

import (
	"log"
	"net/http"
	"time"
)

type DaysSource interface {
	DataDays(from, to time.Time, loc *time.Location) ([]time.Time, error)
	HistoryBounds() (oldest, newest time.Time, ok bool, err error)
}

func (a *API) SetDays(d DaysSource) { a.days = d }

const daysMaxSpan = 92

type daysResponse struct {
	Days   []string `json:"days"`
	Oldest *string  `json:"oldest"`
	Newest *string  `json:"newest"`
}

const dateLayout = "2006-01-02"

func (a *API) handleDays(w http.ResponseWriter, r *http.Request) {
	loc := time.Local
	if a.settings != nil {
		loc = a.settings.Get().Location()
	}
	q := r.URL.Query()
	from, errF := time.ParseInLocation(dateLayout, q.Get("from"), loc)
	to, errT := time.ParseInLocation(dateLayout, q.Get("to"), loc)
	switch {
	case errF != nil || errT != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Specify from and to as YYYY-MM-DD dates"})
		return
	case to.Before(from):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The start date must not be after the end date"})
		return
	case to.Sub(from) > daysMaxSpan*24*time.Hour:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Date range is too long (at most 92 days)"})
		return
	}
	resp := daysResponse{Days: []string{}}
	if a.days == nil {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	days, err := a.days.DataDays(from, to, loc)
	if err != nil {
		log.Printf("history days: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history read error"})
		return
	}
	for _, d := range days {
		resp.Days = append(resp.Days, d.In(loc).Format(dateLayout))
	}
	oldest, newest, ok, err := a.days.HistoryBounds()
	if err != nil {
		log.Printf("history bounds: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "history read error"})
		return
	}
	if ok {
		o, n := oldest.In(loc).Format(dateLayout), newest.In(loc).Format(dateLayout)
		resp.Oldest, resp.Newest = &o, &n
	}
	writeJSON(w, http.StatusOK, resp)
}
