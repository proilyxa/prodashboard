//go:build !windows

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func program(version string) string { return "#!/bin/sh\necho " + version + "\n" }

type fakeGitHub struct{ tag, binary, checksum string }

func newUpdater(t *testing.T, gh *fakeGitHub, current string) (*Updater, string) {
	t.Helper()
	if gh.checksum == "" {
		sum := sha256.Sum256([]byte(gh.binary))
		gh.checksum = hex.EncodeToString(sum[:])
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/"+gh.tag, http.StatusFound)
	})
	mux.HandleFunc("/dl/{tag}/"+checksumsFile, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%064d  other-file\n%s  %s\n", 0, gh.checksum, assetName())
	})
	mux.HandleFunc("/dl/{tag}/"+assetName(), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, gh.binary) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	exe := filepath.Join(t.TempDir(), "prodashboard")
	require.NoError(t, os.WriteFile(exe, []byte(program(current)), 0o755))
	u := New(current, exe, false, nil)
	u.mode, u.state.Mode = ModeNative, ModeNative
	u.src = source{latestPage: srv.URL + "/latest", downloads: srv.URL + "/dl/", client: srv.Client()}
	require.NoError(t, u.Check(context.Background()))
	return u, exe
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"v1.0.1", "v1.0.0", true}, {"v1.10.0", "v1.9.9", true}, {"v2.0.0", "v1.99.99", true},
		{"v1.0.0", "v1.0.0", false}, {"v1.0.0", "v1.0.1", false},
		{"v1.0.1", "dev", false}, {"1.0.1", "v1.0.0", false}, {"v1.0.1-rc1", "v1.0.0", false}, {"v1.01.0", "v1.0.0", false},
	} {
		require.Equal(t, tc.want, Newer(tc.a, tc.b), "%s > %s", tc.a, tc.b)
	}
}

func TestInstallConfirmed(t *testing.T) {
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	rel, err := u.Install(context.Background())
	require.NoError(t, err)
	require.Equal(t, "v1.1.0", rel.Version)
	require.Equal(t, program("v1.1.0"), content(t, exe))
	require.Equal(t, program("v1.0.0"), content(t, exe+".old"))

	back, err := swapper{exe: exe}.recover("v1.1.0")
	require.NoError(t, err)
	require.False(t, back)
	require.NoError(t, u.files.confirm("v1.1.0"))
	require.NoFileExists(t, exe+".update.json")
	back, err = swapper{exe: exe}.recover("v1.1.0")
	require.NoError(t, err)
	require.False(t, back)
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestCrashedVersionRollsBackOnce(t *testing.T) {
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.NoError(t, err)

	back, err := swapper{exe: exe}.recover("v1.1.0")
	require.NoError(t, err)
	require.False(t, back)
	back, err = swapper{exe: exe}.recover("v1.1.0")
	require.NoError(t, err)
	require.True(t, back)
	require.Equal(t, program("v1.0.0"), content(t, exe))

	back, err = swapper{exe: exe}.recover("v1.0.0")
	require.NoError(t, err)
	require.False(t, back)
	require.Contains(t, u.files.lastFailure("v1.0.0"), "v1.1.0 did not start")
	require.Empty(t, u.files.lastFailure("v1.2.0"))
}

func TestBadDownloadsChangeNothing(t *testing.T) {
	for name, gh := range map[string]*fakeGitHub{
		"checksum mismatch": {tag: "v1.1.0", binary: program("v1.1.0"), checksum: fmt.Sprintf("%064d", 1)},
		"does not run":      {tag: "v1.1.0", binary: "#!/bin/sh\nexit 1\n"},
		"wrong version":     {tag: "v1.1.0", binary: program("v9.9.9")},
	} {
		t.Run(name, func(t *testing.T) {
			u, exe := newUpdater(t, gh, "v1.0.0")
			_, err := u.Install(context.Background())
			require.Error(t, err)
			require.Equal(t, program("v1.0.0"), content(t, exe))
			for _, ext := range []string{".new", ".old", ".update.json"} {
				require.NoFileExists(t, exe+ext)
			}
			require.NotEmpty(t, u.State().Error)
			require.False(t, u.State().Busy)
		})
	}
}

func TestNothingToInstall(t *testing.T) {
	u, _ := newUpdater(t, &fakeGitHub{tag: "v1.0.0", binary: program("v1.0.0")}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.ErrorContains(t, err, "up to date")
	require.False(t, u.State().Available)
}

func TestDockerAndDevNeverInstall(t *testing.T) {
	for _, u := range []*Updater{New("v1.0.0", "/x", true, nil), New("dev", "/x", false, nil), New("b6545c4", "/x", true, nil)} {
		u.state.Available, u.state.Latest = true, &Release{Version: "v1.1.0"}
		require.Error(t, u.Start())
	}
}

func TestUnencryptedRedirectIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("http://127.0.0.1:1/x", http.StatusFound))
	defer srv.Close()
	s := github()
	s.downloads = srv.URL + "/"
	_, err := s.checksum(context.Background(), "v1.0.0", assetName())
	require.ErrorContains(t, err, "unencrypted")
}

func installed(t *testing.T) (*Updater, string) {
	t.Helper()
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.NoError(t, err)
	return u, exe
}

func TestSecondUpdateKeepsTheWorkingBackup(t *testing.T) {
	u, exe := installed(t)
	_, err := u.Install(context.Background())
	require.ErrorContains(t, err, "restart ProDashboard first")

	next := New("v1.1.0", exe, false, nil)
	next.mode, next.src = ModeNative, u.src
	next.state.Available, next.state.Latest = true, &Release{Version: "v1.2.0"}
	_, err = next.Install(context.Background())
	require.ErrorContains(t, err, "not been confirmed")
	require.Equal(t, program("v1.0.0"), content(t, exe+".old"))
}

func TestOneUpdateAtATime(t *testing.T) {
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	unlock, err := Lock(exe)
	require.NoError(t, err)
	_, err = u.Install(context.Background())
	require.ErrorIs(t, err, ErrBusy)
	unlock()
	_, err = u.Install(context.Background())
	require.NoError(t, err)
	require.NoFileExists(t, exe+".new")
}

func TestBusyPortIsNotACrash(t *testing.T) {
	_, exe := installed(t)
	for range 3 {
		back, err := swapper{exe: exe}.recover("v1.1.0")
		require.NoError(t, err)
		require.False(t, back)
		ListenFailed("v1.1.0", exe, fmt.Errorf("listen: %w", syscall.EADDRINUSE))
	}
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestMissingBackupKeepsTheProgram(t *testing.T) {
	_, exe := installed(t)
	_, err := swapper{exe: exe}.recover("v1.1.0")
	require.NoError(t, err)
	require.NoError(t, os.Remove(exe+".old"))
	back, err := swapper{exe: exe}.recover("v1.1.0")
	require.Error(t, err)
	require.False(t, back)
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestSecondInstanceIsNoticed(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "prodashboard")
	require.NoError(t, os.WriteFile(exe, nil, 0o755))
	first, err := lockFile(exe)
	require.NoError(t, err)
	require.False(t, OnlyInstance(exe))
	require.NoError(t, first.Close())
	require.True(t, OnlyInstance(exe))
}

func TestCheckWithoutARelease(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"no releases yet": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/releases", http.StatusFound) },
		"refused":         func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
	} {
		srv := httptest.NewServer(h)
		_, err := source{latestPage: srv.URL, client: srv.Client()}.latest(context.Background())
		srv.Close()
		require.Error(t, err, name)
	}
}

func TestOtherListenErrorsCountAsACrash(t *testing.T) {
	_, exe := installed(t)
	_, back := Begin("v1.1.0", exe)
	require.False(t, back)
	ListenFailed("v1.1.0", exe, errors.New("bad address"))
	releaseInstance()
	_, back = Begin("v1.1.0", exe)
	releaseInstance()
	require.True(t, back)
}

func upgraded(t *testing.T, u *Updater) (restarted bool) {
	t.Helper()
	done := make(chan struct{})
	u.restart = func() { close(done) }
	require.NoError(t, u.Upgrade(context.Background()))
	require.ErrorIs(t, u.Upgrade(context.Background()), ErrBusy)
	require.Eventually(t, func() bool {
		select {
		case <-done:
			restarted = true
		default:
		}
		return restarted || !u.State().Busy
	}, 10*time.Second, 5*time.Millisecond)
	return restarted
}

func TestUpgradeFindsAndInstalls(t *testing.T) {
	gh := &fakeGitHub{tag: "v1.0.0", binary: program("v1.1.0")}
	u, exe := newUpdater(t, gh, "v1.0.0")
	require.False(t, upgraded(t, u))
	require.Contains(t, u.State().Error, "already the latest")

	gh.tag = "v1.1.0"
	require.True(t, upgraded(t, u))
	require.Equal(t, program("v1.1.0"), content(t, exe))
	require.Empty(t, u.State().Error)
	require.ErrorIs(t, New("dev", exe, false, nil).Upgrade(context.Background()), ErrManual)
}

func TestRelaunch(t *testing.T) {
	confirmWait = 2 * time.Second
	defer func() { confirmWait = time.Minute }()
	const version = "#!/bin/sh\n[ \"$1\" = version ] && echo v1.1.0 && exit\n"
	const old = "#!/bin/sh\n[ \"$1\" = version ] && echo v1.0.0 && exit\ntouch \"$0.back\"\n"
	for name, tc := range map[string]struct {
		body string
		back bool
	}{
		"confirms":           {"rm \"$0.update.json\"\nsleep 1\n", false},
		"crashes":            {"exit 1\n", true},
		"hangs":              {"exec sleep 30\n", true},
		"no port":            {"echo '{\"from\":\"v1.0.0\",\"to\":\"v1.1.0\",\"no_port\":true}' > \"$0.update.json\"\nexec sleep 4\n", false},
		"no port, then quit": {"echo '{\"from\":\"v1.0.0\",\"to\":\"v1.1.0\",\"no_port\":true}' > \"$0.update.json\"\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: version + tc.body}, "v1.0.0")
			require.NoError(t, os.WriteFile(exe, []byte(old), 0o755))
			_, err := u.Install(context.Background())
			require.NoError(t, err)
			require.NoError(t, RelaunchUpdated(exe))
			if !tc.back {
				require.Equal(t, version+tc.body, content(t, exe))
				return
			}
			require.Equal(t, old, content(t, exe))
			require.Contains(t, u.files.lastFailure("v1.0.0"), "v1.1.0 did not start")
			require.Eventually(t, func() bool { _, err := os.Stat(exe + ".back"); return err == nil }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestWaitCoversTheWholeUpgrade(t *testing.T) {
	slow := "#!/bin/sh\nsleep 0.3\necho v1.1.0\n"
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: slow}, "v1.0.0")
	restarted := false
	u.restart = func() { restarted = true }
	require.NoError(t, u.Upgrade(context.Background()))
	u.Wait()
	require.True(t, restarted)
	require.Equal(t, slow, content(t, exe))

	u, exe = newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: slow}, "v1.0.0")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.NoError(t, u.Upgrade(ctx))
	u.Wait()
	require.Equal(t, program("v1.0.0"), content(t, exe))
	require.NotEmpty(t, u.State().Error)
}

func TestRollbackWithoutAJournal(t *testing.T) {
	u, exe := installed(t)
	p, _ := u.files.load()
	require.NoError(t, os.Remove(u.files.journal()))
	require.NoError(t, os.Mkdir(u.files.journal(), 0o755))
	require.NoError(t, u.files.rollback(p))
	require.Equal(t, program("v1.0.0"), content(t, exe))
}

func TestRunningCopyIsNotRolledBack(t *testing.T) {
	const body = "#!/bin/sh\n[ \"$1\" = version ] && echo v1.1.0 && exit\nexit 1\n"
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: body}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.NoError(t, err)
	other, err := lockFile(exe)
	require.NoError(t, err)
	defer other.Close()
	require.ErrorContains(t, RelaunchUpdated(exe), "a copy of it is running")
	require.Equal(t, body, content(t, exe))
}

func TestUpgradeToInstallsTheSeenRelease(t *testing.T) {
	gh := &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}
	u, exe := newUpdater(t, gh, "v1.0.0")
	u.restart = func() {}
	seen := *u.State().Latest
	gh.tag = "v1.2.0"
	require.NoError(t, u.UpgradeTo(context.Background(), seen))
	u.Wait()
	require.Empty(t, u.State().Error)
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestProgressIsReported(t *testing.T) {
	u, _ := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	var seen []int64
	size := int64(len(program("v1.1.0")))
	require.NoError(t, u.src.download(context.Background(), "v1.1.0", u.files.fresh(), func(done, total int64) {
		require.Equal(t, size, total)
		seen = append(seen, done)
	}))
	require.NotEmpty(t, seen)
	require.Equal(t, size, seen[len(seen)-1])

	var last Progress
	u.restart = func() { last = u.State().Progress }
	require.NoError(t, u.Upgrade(context.Background()))
	u.Wait()
	require.Equal(t, Progress{Step: StepRestart, Version: "v1.1.0"}, last)
}

func TestProgressIsClearedAfterAFailure(t *testing.T) {
	u, _ := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0"), checksum: "0"}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.Error(t, err)
	require.Zero(t, u.State().Progress)
	require.Equal(t, 1, u.State().Failures)
}

func TestNewVersionIsConfirmingUntilItSettles(t *testing.T) {
	_, exe := installed(t)
	next := New("v1.1.0", exe, false, nil)
	next.mode = ModeNative
	require.True(t, next.files.unconfirmed("v1.1.0"))
	next.state.Confirming = true
	next.Confirm()
	require.False(t, next.State().Confirming)
	require.False(t, next.files.unconfirmed("v1.1.0"))
}
