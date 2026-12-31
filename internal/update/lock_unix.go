//go:build !windows

package update

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func lockFile(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f, nil
}

func Lock(exe string) (unlock func(), err error) {
	f, err := lockFile(filepath.Dir(exe))
	if err != nil {
		return nil, err
	}
	return func() { f.Close() }, nil
}

var running *os.File

func OnlyInstance(exe string) bool {
	if exe == "" {
		return true
	}
	f, err := lockFile(exe)
	running = f
	return !errors.Is(err, ErrBusy)
}

func releaseInstance() {
	if running != nil {
		running.Close()
		running = nil
	}
}
