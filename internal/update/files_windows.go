package update

import (
	"errors"
	"io/fs"
	"os"
)

const exeSuffix = ".exe"

func (s swapper) keep() error { return removeOld(s.backup()) }

func (s swapper) replace() error { return exchange(s.fresh(), s.exe, s.backup()) }

func (s swapper) restore() error {
	if _, err := os.Stat(s.backup()); err != nil {
		return err
	}
	if err := removeOld(s.fresh()); err != nil {
		return err
	}
	if err := exchange(s.backup(), s.exe, s.fresh()); err != nil {
		return err
	}
	_ = os.Remove(s.fresh())
	return nil
}

// Windows does not overwrite a running program, but lets it be renamed.
func exchange(from, exe, aside string) error {
	if err := os.Rename(exe, aside); err != nil {
		return err
	}
	if err := os.Rename(from, exe); err != nil {
		return errors.Join(err, os.Rename(aside, exe))
	}
	return nil
}

func removeOld(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
