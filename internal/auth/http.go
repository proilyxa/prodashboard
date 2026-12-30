package auth

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	cookieName = "prodashboard_session"
	maxBody    = 4 << 10

	// Browsers cap cookies at 400 days; the server decides when a session really ends.
	cookieAge = 400 * 24 * time.Hour
)

type Handler struct {
	m     *Manager
	limit *limiter
	login http.Handler

	proxies []netip.Prefix
}

func NewHandler(m *Manager, loginPage http.Handler) *Handler {
	return &Handler{m: m, limit: newLimiter(), login: loginPage}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth", h.handleState)
	mux.HandleFunc("POST /api/auth/login", h.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", h.handleLogout)
	mux.HandleFunc("PUT /api/auth/password", h.handlePassword)
}

func (h *Handler) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublic(r) {
			next.ServeHTTP(w, r)
			return
		}
		token := tokenOf(r)
		if !h.m.Valid(token) {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.Path == "/" {
				h.login.ServeHTTP(w, r)
				return
			}
			reply(w, http.StatusUnauthorized, map[string]string{"error": "login required"})
			return
		}
		if r.URL.Path == "/" && token != "" && h.m.Enabled() {
			setCookie(w, r, token)
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if strings.HasPrefix(r.URL.Path, "/api/stream") {
			ctx, cancel := h.m.Watch(r.Context(), token)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func isPublic(r *http.Request) bool {
	return r.URL.Path == "/healthz" || r.URL.Path == "/api/auth/login" || strings.HasPrefix(r.URL.Path, "/static/")
}

func (h *Handler) handleState(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, map[string]any{"enabled": h.m.Enabled(), "min_length": MinPassword})
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !h.accept(w, r, &body) {
		return
	}
	token, err := h.m.Login(body.Password)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.limit.reset(h.clientIP(r))
	setCookie(w, r, token)
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !fromPage(w, r) {
		return
	}
	if err := h.m.Logout(tokenOf(r)); err != nil {
		h.fail(w, err)
		return
	}
	clearCookie(w, r)
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) handlePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string  `json:"current"`
		New     *string `json:"new"`
	}
	if !h.accept(w, r, &body) {
		return
	}
	if body.New == nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "Malformed request"})
		return
	}
	token, err := h.m.SetPassword(body.Current, *body.New)
	if err != nil {
		if errors.Is(err, ErrPasswordSize) {
			h.limit.reset(h.clientIP(r))
		}
		h.fail(w, err)
		return
	}
	h.limit.reset(h.clientIP(r))
	if token == "" {
		clearCookie(w, r)
	} else {
		setCookie(w, r, token)
	}
	reply(w, http.StatusOK, map[string]bool{"enabled": token != ""})
}

func (h *Handler) accept(w http.ResponseWriter, r *http.Request, body any) bool {
	if !fromPage(w, r) {
		return false
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(body); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "Malformed request"})
		return false
	}
	if wait := h.limit.take(h.clientIP(r)); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		minutes := int(math.Ceil(wait.Minutes()))
		reply(w, http.StatusTooManyRequests, map[string]string{"error": "Too many attempts. Try again in " + strconv.Itoa(minutes) + " min"})
		return false
	}
	return true
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrWrongPassword):
		reply(w, http.StatusForbidden, map[string]string{"error": "Wrong password"})
	case errors.Is(err, ErrPasswordSize):
		reply(w, http.StatusBadRequest, map[string]string{"error": "Use " + strconv.Itoa(MinPassword) + " to " + strconv.Itoa(MaxPassword) + " characters"})
	default:
		log.Printf("auth: %v", err)
		reply(w, http.StatusInternalServerError, map[string]string{"error": "Could not save, see the server log"})
	}
}

// A cross-site HTML form cannot send X-Requested-With.
func fromPage(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != "" {
		return true
	}
	reply(w, http.StatusForbidden, map[string]string{"error": "X-Requested-With header required"})
	return false
}

func tokenOf(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

func setCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, cookie(r, token, int(cookieAge.Seconds())))
}

func clearCookie(w http.ResponseWriter, r *http.Request) { http.SetCookie(w, cookie(r, "", -1)) }

func cookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
