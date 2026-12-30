//go:build !linux

package metrics

import (
	"context"
	"os"
	"time"
)

func SampleThreads(context.Context, string, int32, int64, time.Duration, int, []string) (ProcessThreads, error) {
	return ProcessThreads{}, os.ErrNotExist
}
