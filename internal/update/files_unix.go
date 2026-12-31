//go:build !windows

package update

import "github.com/proilyxa/prodashboard/internal/atomicfile"

const exeSuffix = ""

func (s swapper) keep() error { return atomicfile.Copy(s.exe, s.backup(), 0o755) }

func (s swapper) replace() error { return atomicfile.Rename(s.fresh(), s.exe) }

func (s swapper) restore() error { return atomicfile.Rename(s.backup(), s.exe) }
