package traywin

import "github.com/proilyxa/prodashboard/internal/update"

type checkPhase int

const (
	notChecked checkPhase = iota
	checking
	checked
	checkFailed
)

// An update started from the dashboard makes the last check in the tray outdated.
func phaseAfter(s update.State, phase checkPhase, seenError string) checkPhase {
	if phase != checking && (s.Busy || s.Error != "" && s.Error != seenError) {
		return notChecked
	}
	return phase
}

func updateItem(s update.State, phase checkPhase) (title string, enabled bool) {
	switch {
	case s.Mode != update.ModeNative:
		return "This copy cannot update itself", false
	case s.Busy:
		return "Installing the update…", false
	case phase == checking:
		return "Checking for updates…", false
	case phase == checkFailed:
		return "Check failed, see the log. Try again", true
	case phase == checked && s.Available:
		return "Install " + s.Latest.Version, true
	case phase == checked:
		return "Up to date. Check again", true
	case s.Error != "":
		return "Update failed, see the log. Check again", true
	}
	return "Check for updates", true
}
