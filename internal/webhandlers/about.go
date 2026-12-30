package webhandlers

import (
	"net/http"
	"os"
	"runtime"
	"time"
)

type About struct {
	Version string
	DBPath  string
	Started time.Time
}

func (a *API) SetAbout(v About) { a.about = v }

func (a *API) handleAbout(w http.ResponseWriter, r *http.Request) {
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		if fi, err := os.Stat(a.about.DBPath + suffix); err == nil {
			size += fi.Size()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": a.about.Version, "go": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH,
		"db_path": a.about.DBPath, "db_bytes": size, "started_at": a.about.Started, "env_only": EnvOnly,
	})
}
