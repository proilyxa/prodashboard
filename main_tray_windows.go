//go:build windows

package main

import "github.com/proilyxa/prodashboard/internal/traywin"

func maybeRunTray() bool {
	traywin.Run()
	return true
}
