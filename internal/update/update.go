package update

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const (
	ModeNative = "native"
	ModeDocker = "docker"
	ModeDev    = "dev"

	firstCheck = time.Minute
	checkEvery = 24 * time.Hour
	retryEvery = time.Hour
	settleTime = 10 * time.Second
)

var ErrBusy = errors.New("an update is already running")

type State struct {
	Mode      string    `json:"mode"`
	Current   string    `json:"current"`
	Latest    *Release  `json:"latest"`
	Available bool      `json:"available"`
	Busy      bool      `json:"busy"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

type Updater struct {
	src     source
	files   swapper
	current string
	mode    string
	restart func()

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
	case runtime.GOOS != "linux" || exe == "":
		mode = ModeDev
	}
	u := &Updater{src: github(), files: swapper{exe: exe}, current: current, mode: mode, restart: restart}
	u.state = State{Mode: mode, Current: current}
	if mode == ModeNative {
		u.state.Error = u.files.lastFailure(current)
	}
	return u
}

func Recover(current, exe string) (rolledBack bool, err error) {
	if exe == "" {
		return false, nil
	}
	return swapper{exe: exe}.recover(current)
}

func Postpone(current, exe string) error { return swapper{exe: exe}.postpone(current) }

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
		log.Printf("updated to %s, restarting", rel.Version)
		u.restart()
	}()
	return nil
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
		return Release{}, errors.New("this copy cannot update itself")
	case u.state.Busy:
		return Release{}, ErrBusy
	case !u.state.Available:
		return Release{}, errors.New("already up to date")
	}
	u.state.Busy, u.state.Error = true, ""
	return *u.state.Latest, nil
}

func (u *Updater) finish(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Busy = false
	if err != nil {
		u.state.Error = err.Error()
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
	if err := u.src.download(ctx, rel.Version, u.files.fresh()); err != nil {
		return err
	}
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
