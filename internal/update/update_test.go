//go:build !windows

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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

	back, err := Recover("v1.1.0", exe)
	require.NoError(t, err)
	require.False(t, back)
	require.NoError(t, u.files.confirm("v1.1.0"))
	require.NoFileExists(t, exe+".update.json")
	back, err = Recover("v1.1.0", exe)
	require.NoError(t, err)
	require.False(t, back)
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestCrashedVersionRollsBackOnce(t *testing.T) {
	u, exe := newUpdater(t, &fakeGitHub{tag: "v1.1.0", binary: program("v1.1.0")}, "v1.0.0")
	_, err := u.Install(context.Background())
	require.NoError(t, err)

	back, err := Recover("v1.1.0", exe)
	require.NoError(t, err)
	require.False(t, back)
	back, err = Recover("v1.1.0", exe)
	require.NoError(t, err)
	require.True(t, back)
	require.Equal(t, program("v1.0.0"), content(t, exe))

	back, err = Recover("v1.0.0", exe)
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
		back, err := Recover("v1.1.0", exe)
		require.NoError(t, err)
		require.False(t, back)
		require.NoError(t, Postpone("v1.1.0", exe))
	}
	require.Equal(t, program("v1.1.0"), content(t, exe))
}

func TestMissingBackupKeepsTheProgram(t *testing.T) {
	_, exe := installed(t)
	_, err := Recover("v1.1.0", exe)
	require.NoError(t, err)
	require.NoError(t, os.Remove(exe+".old"))
	back, err := Recover("v1.1.0", exe)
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
