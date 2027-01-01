package traywin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/proilyxa/prodashboard/internal/update"
)

func TestUpdateItem(t *testing.T) {
	newer := &update.Release{Version: "v1.2.0"}
	for _, tc := range []struct {
		state   update.State
		phase   checkPhase
		title   string
		enabled bool
	}{
		{update.State{}, notChecked, "Check for updates", true},
		{update.State{}, checking, "Checking for updates…", false},
		{update.State{Latest: newer}, checked, "Up to date. Check again", true},
		{update.State{Latest: newer, Available: true}, checked, "Install v1.2.0", true},
		{update.State{Latest: newer, Available: true, Busy: true}, notChecked, "Installing the update…", false},
		{update.State{Latest: newer, Available: true, Error: "checksum mismatch"}, notChecked, "Update failed, see the log. Check again", true},
		{update.State{Latest: newer, Available: true, Error: "checksum mismatch"}, checked, "Install v1.2.0", true},
		{update.State{}, checkFailed, "Check failed, see the log. Try again", true},
	} {
		tc.state.Mode = update.ModeNative
		title, enabled := updateItem(tc.state, tc.phase)
		require.Equal(t, tc.title, title)
		require.Equal(t, tc.enabled, enabled, title)
	}
	_, enabled := updateItem(update.State{Mode: update.ModeDev}, notChecked)
	require.False(t, enabled)
}

func TestUpdateFromTheDashboardReplacesTheLastCheck(t *testing.T) {
	failed := update.State{Mode: update.ModeNative, Error: "checksum mismatch", Failures: 2}
	for _, tc := range []struct {
		name  string
		state update.State
		phase checkPhase
		seen  int
		want  checkPhase
		next  int
	}{
		{"an update is running", update.State{Busy: true}, checked, 0, notChecked, 0},
		{"the same error again", failed, checked, 1, notChecked, 2},
		{"a check after the failure", failed, checked, 2, checked, 2},
		{"a failure during a check waits", failed, checking, 1, checking, 1},
		{"nothing happened", update.State{}, checked, 0, checked, 0},
	} {
		phase, seen := phaseAfter(tc.state, tc.phase, tc.seen)
		require.Equal(t, tc.want, phase, tc.name)
		require.Equal(t, tc.next, seen, tc.name)
	}
}
