//go:build !linux

package installer

import "errors"

var errLinuxOnly = errors.New("the dashboard service is available on Linux only")

func Install(string, Options) error { return errLinuxOnly }

func Uninstall(bool) error { return errLinuxOnly }

func Control(string) error { return errLinuxOnly }

func Restart(string) (bool, error) { return false, nil }
