package traywin

import (
	"fmt"
	"strings"
)

type taskState int

const (
	taskUnknown taskState = iota
	taskPresent
	taskAbsent
)

type scheduler struct {
	run      func(args ...string) (output string, err error)
	elevated func(args ...string) error
	notFound []string
	logf     func(format string, args ...any)
}

func (s scheduler) state() taskState {
	out, err := s.run("/Query", "/TN", taskName)
	if err == nil {
		return taskPresent
	}
	for _, msg := range s.notFound {
		if msg != "" && strings.Contains(out, msg) {
			return taskAbsent
		}
	}
	return taskUnknown
}

// schtasks exits with 1 for any failure and localizes the message, so "access denied" cannot be
// recognized. Older agents created the task elevated, and deleting that one needs UAC.
func (s scheduler) remove() error {
	out, err := s.run("/Delete", "/F", "/TN", taskName)
	if err == nil || s.state() == taskAbsent {
		return nil
	}
	s.logf("schtasks /Delete: %v: %s; asking for admin rights", err, strings.TrimSpace(out))
	if err := s.elevated("/Delete", "/F", "/TN", taskName); err != nil {
		return fmt.Errorf("schtasks /Delete as admin: %w", err)
	}
	return nil
}

// Never elevated: any program of this user can edit the XML and would get its task registered
// with admin rights.
func (s scheduler) create(xmlPath string) error {
	args := []string{"/Create", "/F", "/TN", taskName, "/XML", xmlPath}
	out, err := s.run(args...)
	if err == nil {
		return nil
	}
	if s.state() != taskAbsent {
		s.logf("schtasks /Create: %v: %s; removing the old task", err, strings.TrimSpace(out))
		if err := s.remove(); err != nil {
			return err
		}
		if out, err = s.run(args...); err == nil {
			return nil
		}
	}
	return fmt.Errorf("schtasks /Create: %w: %s", err, strings.TrimSpace(out))
}
