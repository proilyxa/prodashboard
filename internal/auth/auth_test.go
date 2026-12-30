package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type memStore struct {
	hash     string
	sessions map[string]time.Time
	err      error
}

func (s *memStore) LoadAuth() (string, []Session, error) {
	var out []Session
	for id, at := range s.sessions {
		out = append(out, Session{id, at})
	}
	return s.hash, out, nil
}

func (s *memStore) SetPassword(hash string, keep []Session) error {
	if s.err != nil {
		return s.err
	}
	s.hash, s.sessions = hash, map[string]time.Time{}
	for _, k := range keep {
		s.sessions[k.ID] = k.Created
	}
	return nil
}

func (s *memStore) AddSession(v Session) error {
	s.sessions[v.ID] = v.Created
	return s.err
}

func (s *memStore) DeleteSessions(ids []string) error {
	for _, id := range ids {
		delete(s.sessions, id)
	}
	return s.err
}

type rig struct {
	*Manager
	st   *memStore
	now  time.Time
	life time.Duration
	web  http.Handler
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{st: &memStore{sessions: map[string]time.Time{}}, now: time.Unix(1_800_000_000, 0), life: 24 * time.Hour}
	r.restart(t)
	return r
}

func (r *rig) restart(t *testing.T) {
	m, err := NewManager(r.st, func() time.Duration { return r.life })
	require.NoError(t, err)
	require.Equal(t, 600_000, m.iter)
	m.now, m.iter = func() time.Time { return r.now }, 1000
	r.Manager = m
	h := NewHandler(m, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("LOGIN PAGE")) }))
	h.limit.now = m.now
	mux := http.NewServeMux()
	h.Register(mux)
	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("DATA")) })
	r.web = h.Protect(mux)
}

func (r *rig) do(method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Requested-With", "fetch")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	}
	w := httptest.NewRecorder()
	r.web.ServeHTTP(w, req)
	return w
}

func cookieIn(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	require.Len(t, w.Result().Cookies(), 1)
	return w.Result().Cookies()[0]
}

func TestNoPasswordMeansOpen(t *testing.T) {
	r := newRig(t)
	require.Equal(t, "DATA", r.do("GET", "/", "", "").Body.String())
	require.Equal(t, "DATA", r.do("GET", "/api/settings", "", "").Body.String())
}

func TestPasswordGuardsEverythingButAssets(t *testing.T) {
	r := newRig(t)
	w := r.do("PUT", "/api/auth/password", "", `{"new":"correct horse"}`)
	require.Equal(t, http.StatusOK, w.Code)
	mine := cookieIn(t, w)
	require.True(t, mine.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, mine.SameSite)

	require.NotContains(t, r.st.hash, "correct horse")
	require.NotContains(t, r.st.sessions, mine.Value)

	require.Equal(t, "LOGIN PAGE", r.do("GET", "/", "", "").Body.String())
	for _, path := range []string{"/api/settings", "/api/metrics/current", "/api/stream", "/api/auth", "/api/update", "/anything"} {
		require.Equal(t, http.StatusUnauthorized, r.do("GET", path, "", "").Code, path)
		require.Equal(t, http.StatusUnauthorized, r.do("GET", path, "forged", "").Code, path)
	}
	require.Equal(t, http.StatusUnauthorized, r.do("PUT", "/api/auth/password", "", `{"current":"correct horse"}`).Code)
	require.Equal(t, "DATA", r.do("GET", "/healthz", "", "").Body.String())
	require.Equal(t, "DATA", r.do("GET", "/static/app.css", "", "").Body.String())
	require.Equal(t, "DATA", r.do("GET", "/api/settings", mine.Value, "").Body.String())
}

func TestLoginAndLogout(t *testing.T) {
	r := newRig(t)
	_, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)

	require.Equal(t, http.StatusForbidden, r.do("POST", "/api/auth/login", "", `{"password":"wrong"}`).Code)
	token := cookieIn(t, r.do("POST", "/api/auth/login", "", `{"password":"correct horse"}`)).Value
	require.True(t, r.Valid(token))

	r.restart(t)
	require.True(t, r.Valid(token))

	require.Equal(t, http.StatusOK, r.do("POST", "/api/auth/logout", token, "").Code)
	require.False(t, r.Valid(token))
	r.restart(t)
	require.False(t, r.Valid(token))
}

func TestSessionLifetime(t *testing.T) {
	r := newRig(t)
	token, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)

	r.now = r.now.Add(24*time.Hour - time.Second)
	require.True(t, r.Valid(token))
	r.now = r.now.Add(time.Second)
	require.False(t, r.Valid(token))

	r.life = 0
	require.False(t, r.Valid(token), "a longer lifetime must not revive an ended session")
	require.Empty(t, r.st.sessions)

	token, err = r.Login("correct horse")
	require.NoError(t, err)
	r.now = r.now.Add(10 * 365 * 24 * time.Hour)
	require.True(t, r.Valid(token))
	require.Equal(t, token, cookieIn(t, r.do("GET", "/", token, "")).Value)

	r.life = 24 * time.Hour
	require.False(t, r.Valid(token))
	require.Empty(t, r.st.sessions)
}

func TestIncompletePasswordChangeKeepsPassword(t *testing.T) {
	r := newRig(t)
	token, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)
	for _, body := range []string{`{"current":"correct horse"}`, `{"current":"correct horse","new":null}`} {
		require.Equal(t, http.StatusBadRequest, r.do("PUT", "/api/auth/password", token, body).Code)
		require.True(t, r.Enabled())
	}
	require.Equal(t, http.StatusOK, r.do("PUT", "/api/auth/password", token, `{"current":"correct horse","new":""}`).Code)
	require.False(t, r.Enabled())
}

func TestAPIAnswersAreNotCached(t *testing.T) {
	r := newRig(t)
	require.Equal(t, "no-store", r.do("GET", "/api/settings", "", "").Header().Get("Cache-Control"))
}

func TestClientBehindProxy(t *testing.T) {
	h := NewHandler(nil, nil)
	require.NoError(t, h.TrustProxies([]string{"172.16.0.0/12", "::ffff:192.0.2.7"}))
	require.Error(t, h.TrustProxies([]string{"proxy.example"}))
	for _, tc := range []struct{ peer, forwarded, want string }{
		{"198.51.100.1:5", "203.0.113.9", "198.51.100.1"},
		{"127.0.0.1:5", "203.0.113.9", "203.0.113.9"},
		{"172.17.0.2:5", "1.1.1.1, 203.0.113.9", "203.0.113.9"},
		{"172.17.0.2:5", "203.0.113.9, 192.0.2.7", "203.0.113.9"},
		{"[::1]:5", "", "::1"},
		{"172.17.0.2:5", "junk", "172.17.0.2"},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.peer
		req.Header.Set("X-Forwarded-For", tc.forwarded)
		require.Equal(t, tc.want, h.clientIP(req), "%+v", tc)
	}
}

func TestChangeAndRemovePassword(t *testing.T) {
	r := newRig(t)
	old, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)

	_, err = r.SetPassword("guess", "another password")
	require.ErrorIs(t, err, ErrWrongPassword)
	_, err = r.SetPassword("correct horse", "short")
	require.ErrorIs(t, err, ErrPasswordSize)
	require.True(t, r.Valid(old))

	next, err := r.SetPassword("correct horse", "another password")
	require.NoError(t, err)
	require.False(t, r.Valid(old))
	require.True(t, r.Valid(next))

	_, err = r.SetPassword("another password", "")
	require.NoError(t, err)
	require.False(t, r.Enabled())
	require.True(t, r.Valid(""))
	require.Empty(t, r.st.sessions)
}

func TestFailedSaveKeepsOldPassword(t *testing.T) {
	r := newRig(t)
	token, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)
	r.st.err = errors.New("disk full")
	_, err = r.SetPassword("correct horse", "")
	require.Error(t, err)
	require.True(t, r.Enabled())
	require.True(t, r.Valid(token))
}

func TestStreamEndsWithItsSession(t *testing.T) {
	r := newRig(t)
	srv := httptest.NewServer(r.web)
	defer srv.Close()
	open := func(token string) <-chan struct{} {
		req, _ := http.NewRequest("GET", srv.URL+"/api/stream", nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		res, err := srv.Client().Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, res.StatusCode)
		done := make(chan struct{})
		go func() { defer res.Body.Close(); _, _ = res.Body.Read(make([]byte, 1)); close(done) }()
		return done
	}
	ends := func(ch <-chan struct{}) {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("stream is still open")
		}
	}

	anonymous := open("")
	token, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)
	ends(anonymous)

	other, err := r.Login("correct horse")
	require.NoError(t, err)
	mine, theirs := open(token), open(other)
	require.NoError(t, r.Logout(other))
	ends(theirs)
	select {
	case <-mine:
		t.Fatal("a stream of another session was closed")
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, r.Logout(token))
	ends(mine)
}

func TestGuessingIsLimited(t *testing.T) {
	r := newRig(t)
	_, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)
	for range maxFailures {
		require.Equal(t, http.StatusForbidden, r.do("POST", "/api/auth/login", "", `{"password":"x"}`).Code)
	}
	w := r.do("POST", "/api/auth/login", "", `{"password":"correct horse"}`)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	require.Equal(t, "300", w.Header().Get("Retry-After"))
	r.now = r.now.Add(failureWindow)
	require.Equal(t, http.StatusOK, r.do("POST", "/api/auth/login", "", `{"password":"correct horse"}`).Code)
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	l := newLimiter()
	for i := range maxTracked * 2 {
		l.take(strings.Repeat("x", i%7) + time.Duration(i).String())
	}
	require.LessOrEqual(t, len(l.seen), maxTracked)
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	r := newRig(t)
	for method, path := range map[string]string{"PUT": "/api/auth/password", "POST": "/api/auth/login"} {
		w := httptest.NewRecorder()
		r.web.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"new":"correct horse"}`)))
		require.Equal(t, http.StatusForbidden, w.Code)
	}
	require.False(t, r.Enabled())
}

func TestSessionCountIsBounded(t *testing.T) {
	r := newRig(t)
	first, err := r.SetPassword("", "correct horse")
	require.NoError(t, err)
	for range maxSessions + 5 {
		r.now = r.now.Add(time.Second)
		r.mu.Lock()
		require.NoError(t, r.makeRoomLocked())
		_, s := r.newSession()
		r.sessions[s.ID] = s.Created
		r.mu.Unlock()
	}
	require.Len(t, r.sessions, maxSessions)
	require.False(t, r.Valid(first))
}

func TestWatchStopsWithRequest(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	watched, stop := r.Watch(ctx, "")
	defer stop()
	cancel()
	<-watched.Done()
}
