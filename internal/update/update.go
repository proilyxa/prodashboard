package update

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const (
	ModeNative = "native"
	ModeDocker = "docker"
	ModeDev    = "dev"

	StepDownload = "download"
	StepInstall  = "install"
	StepRestart  = "restart"

	firstCheck = time.Minute
	checkEvery = 24 * time.Hour
	retryEvery = time.Hour
	settleTime = 10 * time.Second
)

var (
	ErrBusy   = errors.New("an update is already running")
	ErrManual = errors.New("this copy cannot update itself")
)

type State struct {
	Mode       string    `json:"mode"`
	Current    string    `json:"current"`
	Latest     *Release  `json:"latest"`
	Available  bool      `json:"available"`
	Busy       bool      `json:"busy"`
	Progress   Progress  `json:"progress,omitzero"`
	Confirming bool      `json:"confirming,omitempty"`
	Error      string    `json:"error,omitempty"`
	CheckedAt  time.Time `json:"checked_at,omitzero"`
	Failures   int       `json:"-"`
}

type Progress struct {
	Step    string `json:"step"`
	Version string `json:"version"`
	Done    int64  `json:"done,omitempty"`
	Total   int64  `json:"total,omitempty"`
}

type Updater struct {
	src     source
	files   swapper
	current string
	mode    string
	restart func()

	upgrading sync.WaitGroup

	mu    sync.Mutex
	state State
}

func New(current, exe string, docker bool, restart func()) *Updater {
	mode := ModeNative
	switch {
	case !IsRelease(current):
		mode = ModeDev
	case docker:
		mode = ModeDocker
	case exe == "" || runtime.GOOS != "linux" && runtime.GOOS != "windows":
		mode = ModeDev
	}
	u := &Updater{src: github(), files: swapper{exe: exe}, current: current, mode: mode, restart: restart}
	u.state = State{Mode: mode, Current: current}
	if mode == ModeNative {
		u.state.Error = u.files.lastFailure(current)
		u.state.Confirming = u.files.unconfirmed(current)
	}
	return u
}

// Begin must run before anything that can fail in a broken release.
func Begin(current, exe string) (owner, rolledBack bool) {
	if owner = OnlyInstance(exe); !owner || exe == "" {
		return owner, false
	}
	rolledBack, err := swapper{exe: exe}.recover(current)
	if err != nil {
		log.Printf("update recovery: %v", err)
	}
	if rolledBack {
		log.Printf("%s did not start properly, going back to the previous version", current)
	}
	return owner, rolledBack
}

const (
	wsaAddrInUse    = syscall.Errno(10048)
	wsaAddrNotAvail = syscall.Errno(10049)
)

// ListenFailed keeps a busy port from being taken for a broken release.
func ListenFailed(current, exe string, err error) {
	busy := errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EADDRNOTAVAIL) ||
		errors.Is(err, wsaAddrInUse) || errors.Is(err, wsaAddrNotAvail)
	if !busy || exe == "" {
		return
	}
	if err := (swapper{exe: exe}).postpone(current); err != nil {
		log.Printf("update recovery: %v", err)
	}
}

func (u *Updater) State() State {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

func (u *Updater) Confirm() {
	if u.mode != ModeNative {
		return
	}
	if err := u.files.confirm(u.current); err != nil {
		log.Printf("confirm %s: %v", u.current, err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Confirming = false
}

func (u *Updater) Run(ctx context.Context, enabled func() bool) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(settleTime):
		u.Confirm()
	}
	if !IsRelease(u.current) {
		return
	}
	wait := firstCheck
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = checkEvery
		if !enabled() {
			wait = retryEvery
			continue
		}
		if err := u.Check(ctx); err != nil && ctx.Err() == nil {
			log.Printf("update check: %v", err)
			wait = retryEvery
		}
	}
}

func (u *Updater) Check(ctx context.Context) error {
	rel, err := u.src.latest(ctx)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Latest, u.state.CheckedAt = &rel, time.Now()
	u.state.Available = Newer(rel.Version, u.current)
	return nil
}

func (u *Updater) Start() error {
	rel, err := u.begin()
	if err != nil {
		return err
	}
	go func() {
		if err := u.install(context.Background(), rel); err != nil {
			log.Printf("update to %s: %v", rel.Version, err)
			u.finish(err)
			return
		}
		u.restarting(rel)
	}()
	return nil
}

// Upgrade is Check and Start in one step, for a program without a page of its own.
func (u *Updater) Upgrade(ctx context.Context) error { return u.startUpgrade(ctx, u.src.latest) }

// UpgradeTo installs the release that the last check found and the user has seen.
func (u *Updater) UpgradeTo(ctx context.Context, rel Release) error {
	return u.startUpgrade(ctx, func(context.Context) (Release, error) { return rel, nil })
}

func (u *Updater) startUpgrade(ctx context.Context, find func(context.Context) (Release, error)) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.mode != ModeNative:
		return ErrManual
	case u.state.Busy:
		return ErrBusy
	}
	u.state.Busy, u.state.Error = true, ""
	u.upgrading.Go(func() {
		rel, err := u.upgrade(ctx, find)
		if err != nil {
			log.Printf("update: %v", err)
			u.finish(err)
			return
		}
		u.restarting(rel)
	})
	return nil
}

func (u *Updater) restarting(rel Release) {
	log.Printf("updated to %s, restarting", rel.Version)
	u.progress(Progress{Step: StepRestart, Version: rel.Version})
	u.restart()
}

func (u *Updater) progress(p Progress) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Progress = p
}

// Wait must come before the program exits, or it may leave while its own file is being replaced.
func (u *Updater) Wait() { u.upgrading.Wait() }

func (u *Updater) upgrade(ctx context.Context, find func(context.Context) (Release, error)) (Release, error) {
	rel, err := find(ctx)
	if err != nil {
		return rel, err
	}
	if !Newer(rel.Version, u.current) {
		return rel, fmt.Errorf("%s is already the latest release", u.current)
	}
	return rel, u.install(ctx, rel)
}

func (u *Updater) Install(ctx context.Context) (Release, error) {
	rel, err := u.begin()
	if err != nil {
		return rel, err
	}
	err = u.install(ctx, rel)
	u.finish(err)
	return rel, err
}

func (u *Updater) begin() (Release, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.mode != ModeNative:
		return Release{}, ErrManual
	case u.state.Busy:
		return Release{}, ErrBusy
	case !u.state.Available:
		return Release{}, errors.New("already up to date")
	}
	u.state.Busy, u.state.Error = true, ""
	u.state.Progress = Progress{Step: StepDownload, Version: u.state.Latest.Version}
	return *u.state.Latest, nil
}

func (u *Updater) finish(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Busy, u.state.Progress = false, Progress{}
	if err != nil {
		u.state.Error = err.Error()
		u.state.Failures++
	}
}

func (u *Updater) install(ctx context.Context, rel Release) error {
	unlock, err := Lock(u.files.exe)
	if err != nil {
		return err
	}
	defer unlock()
	if err := u.files.ready(ctx, u.current); err != nil {
		return err
	}
	defer os.Remove(u.files.fresh())
	u.progress(Progress{Step: StepDownload, Version: rel.Version})
	err = u.src.download(ctx, rel.Version, u.files.fresh(), func(done, total int64) {
		u.progress(Progress{Step: StepDownload, Version: rel.Version, Done: done, Total: total})
	})
	if err != nil {
		return err
	}
	u.progress(Progress{Step: StepInstall, Version: rel.Version})
	return u.files.swap(ctx, u.current, rel.Version)
}

func Executable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}
