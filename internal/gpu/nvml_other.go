//go:build !windows

package gpu

import "context"

func collectNVIDIANVML(ctx context.Context) ([]GPU, bool) { return nil, false }
