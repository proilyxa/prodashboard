package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

func Lock(string) (unlock func(), err error) { return func() {}, nil }

var running windows.Handle

func OnlyInstance(exe string) bool {
	if exe == "" {
		return true
	}
	sum := sha256.Sum256([]byte(strings.ToLower(exe)))
	name, err := windows.UTF16PtrFromString(`Global\ProDashboard-` + hex.EncodeToString(sum[:8]))
	if err != nil {
		return true
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(h)
		return false
	}
	running = h
	return !errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

func releaseInstance() {
	if running != 0 {
		_ = windows.CloseHandle(running)
		running = 0
	}
}
