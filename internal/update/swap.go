package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/proilyxa/prodashboard/internal/atomicfile"
)

type pending struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Started bool   `json:"started"`
	Failed  bool   `json:"failed"`
}

type swapper struct{ exe string }

func (s swapper) backup() string  { return s.exe + ".old" }
func (s swapper) fresh() string   { return s.exe + ".new" }
func (s swapper) journal() string { return s.exe + ".update.json" }

func (s swapper) load() (pending, bool) {
	var p pending
	data, err := os.ReadFile(s.journal())
	if err != nil || json.Unmarshal(data, &p) != nil {
		return pending{}, false
	}
	return p, true
}

func (s swapper) save(p pending) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return atomicfile.Write(s.journal(), strings.NewReader(string(data)), 0o644)
}

func (s swapper) ready(ctx context.Context, current string) error {
	if err := checkRuns(ctx, s.exe, current); err != nil {
		return errors.New("the installed file is not the version that is running, restart ProDashboard first")
	}
	if p, ok := s.load(); ok && !p.Failed && p.To == current {
		return fmt.Errorf("%s has not been confirmed yet, start it and try again in a minute", current)
	}
	return nil
}

func (s swapper) swap(ctx context.Context, from, to string) error {
	if err := checkRuns(ctx, s.fresh(), to); err != nil {
		return fmt.Errorf("the new version: %w", err)
	}
	cur, err := os.Open(s.exe)
	if err != nil {
		return err
	}
	defer cur.Close()
	if err := atomicfile.Write(s.backup(), cur, 0o755); err != nil {
		return fmt.Errorf("keep the current version: %w", err)
	}
	if err := s.save(pending{From: from, To: to}); err != nil {
		return err
	}
	if err := atomicfile.Rename(s.fresh(), s.exe); err != nil {
		return errors.Join(err, atomicfile.Remove(s.journal()))
	}
	return nil
}

func checkRuns(ctx context.Context, exe, want string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "version").Output()
	if err != nil {
		return fmt.Errorf("does not run on this system: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		return fmt.Errorf("reports version %q instead of %q", got, want)
	}
	return nil
}

// A new version that started once and never confirmed itself has crashed: the previous one comes back.
func (s swapper) recover(current string) (rolledBack bool, err error) {
	p, ok := s.load()
	if !ok || p.Failed || p.To != current {
		return false, nil
	}
	if !p.Started {
		p.Started = true
		if err = s.save(p); err == nil {
			return false, nil
		}
	}
	if rerr := atomicfile.Rename(s.backup(), s.exe); rerr != nil {
		return false, errors.Join(err, rerr)
	}
	p.Failed = true
	return true, errors.Join(err, s.save(p))
}

func (s swapper) postpone(current string) error {
	p, ok := s.load()
	if !ok || p.Failed || p.To != current {
		return nil
	}
	p.Started = false
	return s.save(p)
}

func (s swapper) confirm(current string) error {
	if p, ok := s.load(); ok && !p.Failed && p.To == current {
		return atomicfile.Remove(s.journal())
	}
	return nil
}

func (s swapper) lastFailure(current string) string {
	if p, ok := s.load(); ok && p.Failed && p.From == current {
		return fmt.Sprintf("%s did not start, %s is back", p.To, p.From)
	}
	return ""
}
