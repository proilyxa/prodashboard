package gpuagent

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/update"
)

type updater interface {
	State() update.State
	Upgrade(ctx context.Context) error
}

type Agent struct {
	version, exe string
	upd          *update.Updater
	ctx          context.Context
	stop         context.CancelFunc
	restarting   atomic.Bool
}

func New(ctx context.Context, version, exe string, docker bool) *Agent {
	a := &Agent{version: version, exe: exe}
	a.ctx, a.stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	a.upd = update.New(version, exe, docker, func() {
		a.restarting.Store(a.ctx.Err() == nil)
		a.stop()
	})
	return a
}

func (a *Agent) UpdateState() update.State { return a.upd.State() }

func (a *Agent) CheckUpdate() error { return a.upd.Check(a.ctx) }

func (a *Agent) UpgradeTo(rel update.Release) error { return a.upd.UpgradeTo(a.ctx, rel) }

func (a *Agent) Run() (restart bool, err error) {
	defer a.stop()
	cfg, err := gpu.LoadAgentConfig()
	if err != nil {
		return false, err
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		update.ListenFailed(a.version, a.exe, err)
		return false, err
	}
	srv := &http.Server{Handler: handler(a.ctx, gpu.AgentHandler(cfg), a.upd), ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-a.ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("gpu-agent %s listening on %s (poll %ds, config %s)", a.version, cfg.Addr, cfg.PollIntervalSeconds, gpu.ConfigPath())
	go a.upd.Run(a.ctx, func() bool { return false })
	err = srv.Serve(ln)
	a.stop()
	<-stopped
	a.upd.Wait()
	if !errors.Is(err, http.ErrServerClosed) {
		return false, err
	}
	a.upd.Confirm()
	return a.restarting.Load(), nil
}

// The agent has no password, so a request carries no address and no file: the agent itself picks the
// latest release of this project.
func handler(ctx context.Context, cards http.Handler, upd updater) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		status(upd.State()).WriteHeader(w.Header())
		cards.ServeHTTP(w, r)
	})
	mux.HandleFunc("POST /update", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") == "" {
			http.Error(w, "X-Requested-With header required", http.StatusForbidden)
			return
		}
		if err := upd.Upgrade(ctx); err != nil && !errors.Is(err, update.ErrBusy) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}

func status(s update.State) gpu.AgentUpdate {
	u := gpu.AgentUpdate{Build: s.Current, Update: gpu.AgentUpdateReady}
	switch {
	case s.Mode != update.ModeNative:
		u.Update = gpu.AgentUpdateManual
	case s.Busy:
		u.Update = gpu.AgentUpdateBusy
	case s.Error != "":
		u.Update, u.UpdateError = gpu.AgentUpdateFailed, s.Error
	}
	return u
}
