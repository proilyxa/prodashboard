package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/proilyxa/prodashboard/internal/agentsvc"
	"github.com/proilyxa/prodashboard/internal/auth"
	"github.com/proilyxa/prodashboard/internal/collector"
	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/energy"
	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/settings"
	"github.com/proilyxa/prodashboard/internal/store"
	"github.com/proilyxa/prodashboard/internal/update"
	"github.com/proilyxa/prodashboard/internal/webhandlers"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static/*
var staticFS embed.FS

var version string

func buildVersion() string {
	if version != "" {
		return version
	}
	rev, dirty := "", ""
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch {
			case s.Key == "vcs.revision" && len(s.Value) >= 7:
				rev = s.Value[:7]
			case s.Key == "vcs.modified" && s.Value == "true":
				dirty = "+"
			}
		}
	}
	if rev == "" {
		return "dev"
	}
	return rev + dirty
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "gpu-agent" {
		sub := ""
		if len(os.Args) > 2 {
			sub = os.Args[2]
		}
		runGPUAgent(sub)
		return
	}
	if len(os.Args) > 1 {
		if err := runCommand(os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if maybeRunTray() {
		return
	}

	exe, env := update.Executable(), os.Environ()
	rolledBack, owner := false, update.OnlyInstance(exe)
	if owner {
		var err error
		if rolledBack, err = update.Recover(buildVersion(), exe); err != nil {
			log.Printf("update recovery: %v", err)
		}
	}
	if rolledBack {
		log.Printf("%s did not start properly, going back to the previous version", buildVersion())
	}
	if rolledBack || runServer(exe, owner) {
		log.Fatalf("restart: %v", replaceProcess(exe, env))
	}
}

func loadEnvFile() (string, error) {
	dir := config.ExeDir()
	if dir == "" {
		return "", nil
	}
	path := filepath.Join(dir, ".env")
	loaded, err := config.LoadDotEnv(path)
	if err != nil {
		return "", fmt.Errorf("load env file: %w", err)
	}
	if !loaded {
		return "", nil
	}
	return path, nil
}

func runGPUAgent(sub string) {
	switch sub {
	case "", "run":
		cfg, err := gpu.LoadAgentConfig()
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("gpu-agent listening on %s (poll %ds, config %s)", cfg.Addr, cfg.PollIntervalSeconds, gpu.ConfigPath())
		log.Fatal(gpu.ServeAgent(cfg))
	case "install", "uninstall", "start", "stop", "status":
		if err := agentsvc.Control(sub); err != nil {
			log.Fatalf("%s: %v", sub, err)
		}
	default:
		log.Fatalf("unknown gpu-agent subcommand %q (use: run | install | uninstall | start | stop | status)", sub)
	}
}

func runServer(exe string, owner bool) (restart bool) {
	envFile, err := loadEnvFile()
	if err != nil {
		log.Fatal(err)
	}
	if envFile != "" {
		log.Printf("env file: %s", envFile)
	}
	cfg := config.Load()
	log.Printf("database: %s", cfg.DBPath)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		if owner && (errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
			if err := update.Postpone(buildVersion(), exe); err != nil {
				log.Printf("update recovery: %v", err)
			}
		}
		log.Fatalf("listen: %v", err)
	}

	tmpls, err := template.ParseFS(templatesFS, "templates/*.html")
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}
	staticSub, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatalf("static subfs: %v", err)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	sm, err := settings.NewManager(st, settings.Defaults(cfg))
	if err != nil {
		log.Fatalf("load settings: %v", err)
	}

	meter := energy.NewMeter(st, sm.Get)
	if err := meter.Backfill(st); err != nil {
		log.Printf("energy backfill: %v", err)
	}
	if err := meter.SeedTariff(time.Now()); err != nil {
		log.Printf("tariff history: %v", err)
	}
	meter.SetTariffApplier(sm.ApplyTariff)

	col := collector.New(cfg.SysPath, cfg.ProcPath, cfg.HostRoot, sm, st, meter)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var workers sync.WaitGroup
	workers.Go(func() { col.Run(ctx) })
	workers.Go(func() { runMaintenance(ctx, st, sm.Get, meter.CloseMonths) })

	var restarting atomic.Bool
	program := exe
	if !owner {
		log.Print("another copy of this program is running, updates are off in this one")
		program = ""
	}
	upd := update.New(buildVersion(), program, inDocker(), func() {
		restarting.Store(ctx.Err() == nil)
		stop()
	})

	access, err := auth.NewManager(st, func() time.Duration { return sm.Get().SessionLifetime() })
	if err != nil {
		log.Fatal(err)
	}
	guard := auth.NewHandler(access, page(tmpls, "login.html", func() any { return nil }))
	if err := guard.TrustProxies(cfg.TrustedProxies); err != nil {
		log.Fatal(err)
	}

	api := webhandlers.NewAPI(col, st)
	api.SetUpdater(upd)
	api.SetSysPath(cfg.SysPath)
	api.SetSettings(sm)
	api.SetEnergy(meter)
	api.SetTariffs(meter)
	api.SetCoreTypes(col)
	api.SetThreads(col)
	api.SetVMs(col)
	api.SetGPUCardEditor(col)
	api.SetAbout(webhandlers.About{Version: buildVersion(), DBPath: cfg.DBPath, Started: time.Now()})

	mux := http.NewServeMux()
	api.Register(mux)
	guard.Register(mux)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
	mux.Handle("GET /{$}", page(tmpls, "index.html", func() any { return api.Boot(time.Now()) }))

	srv := &http.Server{
		Handler:           guard.Protect(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	log.Printf("prodashboard %s listening on %s", buildVersion(), cfg.Addr)
	go upd.Run(ctx, func() bool { return sm.Get().UpdateCheck })
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
	<-stopped
	waitUpTo(10*time.Second, &workers)
	upd.Confirm()
	return restarting.Load()
}

func waitUpTo(limit time.Duration, wg *sync.WaitGroup) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		log.Print("some work did not finish in time")
	}
}

func page(tmpls *template.Template, name string, data func() any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		if err := tmpls.ExecuteTemplate(w, name, data()); err != nil {
			log.Printf("render %s: %v", name, err)
		}
	})
}

type tierStore interface {
	Rollup(now time.Time) error
	PruneTiers(rawBefore, rollupBefore, hourlyBefore time.Time) error
}

const (
	rollupEvery = time.Minute
	pruneEvery  = time.Hour
)

// The order matters: roll up and close months before pruning, or unprocessed rows are lost.
func runMaintenance(ctx context.Context, st tierStore, cur func() settings.Settings, closeMonths func(now time.Time) error) {
	rollup := func() bool {
		if err := st.Rollup(time.Now()); err != nil {
			log.Printf("rollup: %v", err)
			return false
		}
		return true
	}
	prune := func(rolledUp, monthsClosed bool) {
		raw, rolled, hourly := pruneCutoffs(cur(), time.Now())
		if !rolledUp {
			raw = time.Time{}
		}
		if !monthsClosed {
			hourly = time.Time{}
		}
		if err := st.PruneTiers(raw, rolled, hourly); err != nil {
			log.Printf("prune: %v", err)
		}
	}
	closeM := func() bool {
		if err := closeMonths(time.Now()); err != nil {
			log.Printf("energy months: %v", err)
			return false
		}
		return true
	}
	prune(rollup(), closeM())
	rt := time.NewTicker(rollupEvery)
	defer rt.Stop()
	pt := time.NewTicker(pruneEvery)
	defer pt.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-rt.C:
			rollup()
			closeM()
		case <-pt.C:
			prune(rollup(), closeM())
		}
	}
}

const minHourlyDays = 62

func pruneCutoffs(s settings.Settings, now time.Time) (raw, rollup, hourly time.Time) {
	day := 24 * time.Hour
	raw = now.Add(-time.Duration(s.RawRetentionDays) * day)
	rollup = now.Add(-time.Duration(s.RollupRetentionDays) * day)
	hourly = now.Add(-time.Duration(max(s.RollupRetentionDays, minHourlyDays)) * day)
	return raw, rollup, hourly
}
