package update

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var confirmWait = time.Minute

const killWait = 10 * time.Second

func Relaunch(exe string) error {
	releaseInstance()
	_, err := launch(exe)
	return err
}

// RelaunchUpdated replaces exec where the system has none and nobody restarts a crashed program: the
// old process stays until the new one confirms itself, and otherwise brings itself back.
func RelaunchUpdated(exe string) error {
	releaseInstance()
	s := swapper{exe: exe}
	p, _ := s.load()
	child, err := launch(exe)
	if err == nil && s.waitSettled(child) {
		return nil
	}
	if !OnlyInstance(exe) {
		return errors.New("the new version is not confirmed, but a copy of it is running, so it stays")
	}
	log.Printf("%s did not start properly, going back to %s", p.To, p.From)
	if err := s.rollback(p); err != nil {
		return err
	}
	return Relaunch(exe)
}

func launch(exe string) (*exec.Cmd, error) {
	c := exec.Command(exe)
	c.Dir = filepath.Dir(exe)
	return c, c.Start()
}

func (s swapper) waitSettled(child *exec.Cmd) bool {
	exited := make(chan struct{})
	go func() {
		_ = child.Wait()
		close(exited)
	}()
	limit := time.After(confirmWait)
	for {
		select {
		case <-exited:
			return s.confirmed() || s.withoutPort()
		case <-limit:
			if s.confirmed() || s.withoutPort() {
				return true
			}
			if err := child.Process.Kill(); err != nil {
				log.Printf("stop the new version: %v", err)
			}
			select {
			case <-exited:
			case <-time.After(killWait):
			}
			return false
		case <-time.After(200 * time.Millisecond):
			if s.confirmed() {
				return true
			}
		}
	}
}

func (s swapper) confirmed() bool {
	_, err := os.Stat(s.journal())
	return errors.Is(err, fs.ErrNotExist)
}

func (s swapper) withoutPort() bool {
	p, ok := s.load()
	return ok && p.NoPort
}
