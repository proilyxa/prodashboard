//go:build !linux

package metrics

import (
	"errors"
	"time"
)

type enginePerf struct{}

func openEnginePerf(string, string, bool) (*enginePerf, error) {
	return nil, errors.New("not supported on this OS")
}

func (*enginePerf) sample(time.Time) (busy, freq *float64) { return nil, nil }
func (*enginePerf) close()                                 {}
