//go:build !windows

package main

import (
	"os"
	"syscall"
)

func replaceProcess(exe string, env []string) error { return syscall.Exec(exe, os.Args, env) }
