package traywin

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	notFoundRU = "Не удается найти указанный файл."
	deniedRU   = "Ошибка: Отказано в доступе."

	deleteCmd = "/Delete /F /TN " + taskName
	queryCmd  = "/Query /TN " + taskName
	createCmd = "/Create /F /TN " + taskName + " /XML t.xml"
)

func fakeScheduler(answers map[string]string, elevated error) (scheduler, *[]string) {
	calls := &[]string{}
	return scheduler{
		run: func(args ...string) (string, error) {
			*calls = append(*calls, strings.Join(args, " "))
			if out, fails := answers[args[0]]; fails {
				return out, errors.New("exit status 1")
			}
			return "", nil
		},
		elevated: func(args ...string) error {
			*calls = append(*calls, "UAC "+strings.Join(args, " "))
			if elevated == nil {
				clear(answers)
			}
			return elevated
		},
		notFound: []string{"", "The system cannot find the file specified.", notFoundRU},
		logf:     func(string, ...any) {},
	}, calls
}

func TestChangeWithoutElevation(t *testing.T) {
	s, calls := fakeScheduler(nil, nil)
	require.NoError(t, s.remove())
	require.NoError(t, s.create("t.xml"))
	require.Equal(t, []string{deleteCmd, createCmd}, *calls)
}

func TestRemoveAsksForAdmin(t *testing.T) {
	for name, answers := range map[string]map[string]string{
		"denied":        {"/Delete": deniedRU},
		"state unknown": {"/Delete": "RPC", "/Query": "RPC"},
	} {
		t.Run(name, func(t *testing.T) {
			s, calls := fakeScheduler(answers, nil)
			require.NoError(t, s.remove())
			require.Equal(t, []string{deleteCmd, queryCmd, "UAC " + deleteCmd}, *calls)
		})
	}
	declined := errors.New("cancelled")
	s, _ := fakeScheduler(map[string]string{"/Delete": deniedRU}, declined)
	require.ErrorIs(t, s.remove(), declined)
}

func TestRemoveMissingTask(t *testing.T) {
	missing := "Ошибка: " + notFoundRU
	s, calls := fakeScheduler(map[string]string{"/Delete": missing, "/Query": missing}, nil)
	require.NoError(t, s.remove())
	require.Equal(t, []string{deleteCmd, queryCmd}, *calls)
}

func TestCreateReplacesOldTask(t *testing.T) {
	s, calls := fakeScheduler(map[string]string{"/Create": deniedRU, "/Delete": deniedRU}, nil)
	require.NoError(t, s.create("t.xml"))
	require.Equal(t, []string{createCmd, queryCmd, deleteCmd, queryCmd, "UAC " + deleteCmd, createCmd}, *calls)

	declined := errors.New("cancelled")
	s, _ = fakeScheduler(map[string]string{"/Create": deniedRU, "/Delete": deniedRU}, declined)
	require.ErrorIs(t, s.create("t.xml"), declined)
}

func TestCreateFails(t *testing.T) {
	s, calls := fakeScheduler(map[string]string{"/Create": deniedRU, "/Query": notFoundRU}, nil)
	require.ErrorContains(t, s.create("t.xml"), deniedRU)
	require.Equal(t, []string{createCmd, queryCmd}, *calls)
}

func TestState(t *testing.T) {
	s, _ := fakeScheduler(nil, nil)
	require.Equal(t, taskPresent, s.state())
	s, _ = fakeScheduler(map[string]string{"/Query": "ERROR: " + notFoundRU}, nil)
	require.Equal(t, taskAbsent, s.state())
	s, _ = fakeScheduler(map[string]string{"/Query": "ERROR: The RPC server is unavailable."}, nil)
	require.Equal(t, taskUnknown, s.state())
}
