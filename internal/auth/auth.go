package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MinPassword = 8
	MaxPassword = 128

	iterations  = 600_000
	maxSessions = 100

	watchEvery = 5 * time.Second
)

var (
	ErrWrongPassword = errors.New("wrong password")
	ErrPasswordSize  = fmt.Errorf("password must be %d to %d characters long", MinPassword, MaxPassword)
)

type Session struct {
	ID      string
	Created time.Time
}

type Store interface {
	LoadAuth() (hash string, sessions []Session, err error)
	SetPassword(hash string, keep []Session) error
	AddSession(s Session) error
	DeleteSessions(ids []string) error
}

type Manager struct {
	st       Store
	lifetime func() time.Duration
	now      func() time.Time
	iter     int

	mu       sync.Mutex
	hash     string
	sessions map[string]time.Time
	life     time.Duration
	changed  chan struct{}

	hashing sync.Mutex
}

func NewManager(st Store, lifetime func() time.Duration) (*Manager, error) {
	hash, sessions, err := st.LoadAuth()
	if err != nil {
		return nil, fmt.Errorf("load password: %w", err)
	}
	m := &Manager{st: st, lifetime: lifetime, now: time.Now, iter: iterations, hash: hash, life: lifetime(), sessions: map[string]time.Time{}, changed: make(chan struct{})}
	for _, s := range sessions {
		m.sessions[s.ID] = s.Created
	}
	if err := m.dropLocked(m.expiredLocked()); err != nil {
		return nil, fmt.Errorf("drop old sessions: %w", err)
	}
	return m, nil
}

func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hash != ""
}

func (m *Manager) Valid(token string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.validLocked(token)
}

func (m *Manager) validLocked(token string) bool {
	if m.hash == "" {
		return true
	}
	m.followLifetimeLocked()
	if token == "" {
		return false
	}
	created, ok := m.sessions[sessionID(token)]
	return ok && !m.expired(created)
}

func (m *Manager) expired(created time.Time) bool {
	return m.life > 0 && m.now().Sub(created) >= m.life
}

func (m *Manager) expiredLocked() []string {
	var ids []string
	for id, created := range m.sessions {
		if m.expired(created) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Sessions that ended under the old lifetime are dropped first, or a longer one would revive them.
func (m *Manager) followLifetimeLocked() {
	life := m.lifetime()
	if life == m.life {
		return
	}
	ids := m.expiredLocked()
	m.life = life
	if err := m.dropLocked(append(ids, m.expiredLocked()...)); err != nil {
		log.Printf("auth: drop old sessions: %v", err)
	}
}

func (m *Manager) Login(password string) (string, error) {
	m.mu.Lock()
	hash := m.hash
	m.mu.Unlock()
	if !m.matches(hash, password) {
		return "", ErrWrongPassword
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hash != hash {
		return "", ErrWrongPassword
	}
	if err := m.makeRoomLocked(); err != nil {
		return "", err
	}
	token, s := m.newSession()
	if err := m.st.AddSession(s); err != nil {
		return "", err
	}
	m.sessions[s.ID] = s.Created
	return token, nil
}

func (m *Manager) SetPassword(current, next string) (string, error) {
	m.mu.Lock()
	hash := m.hash
	m.mu.Unlock()
	if hash != "" && !m.matches(hash, current) {
		return "", ErrWrongPassword
	}
	newHash := ""
	if next != "" {
		if n := utf8.RuneCountInString(next); n < MinPassword || n > MaxPassword {
			return "", ErrPasswordSize
		}
		var err error
		if newHash, err = m.derive(next); err != nil {
			return "", err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hash != hash {
		return "", ErrWrongPassword
	}
	sessions, token := map[string]time.Time{}, ""
	var keep []Session
	if newHash != "" {
		var s Session
		token, s = m.newSession()
		sessions[s.ID], keep = s.Created, []Session{s}
	}
	if err := m.st.SetPassword(newHash, keep); err != nil {
		return "", err
	}
	m.hash, m.sessions = newHash, sessions
	m.notifyLocked()
	return token, nil
}

func (m *Manager) Logout(token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := sessionID(token)
	if _, ok := m.sessions[id]; !ok {
		return nil
	}
	if err := m.st.DeleteSessions([]string{id}); err != nil {
		return err
	}
	delete(m.sessions, id)
	m.notifyLocked()
	return nil
}

func (m *Manager) Watch(ctx context.Context, token string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer cancel()
		recheck := time.NewTicker(watchEvery)
		defer recheck.Stop()
		for {
			m.mu.Lock()
			ok, changed := m.validLocked(token), m.changed
			m.mu.Unlock()
			if !ok {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-changed:
			case <-recheck.C:
			}
		}
	}()
	return ctx, cancel
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

func (m *Manager) makeRoomLocked() error {
	m.followLifetimeLocked()
	drop := m.expiredLocked()
	if len(drop) == 0 && len(m.sessions) >= maxSessions {
		oldest, at := "", time.Time{}
		for id, created := range m.sessions {
			if oldest == "" || created.Before(at) {
				oldest, at = id, created
			}
		}
		drop = append(drop, oldest)
	}
	return m.dropLocked(drop)
}

func (m *Manager) dropLocked(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		delete(m.sessions, id)
	}
	m.notifyLocked()
	return m.st.DeleteSessions(ids)
}

func (m *Manager) newSession() (string, Session) {
	token := rand.Text()
	return token, Session{ID: sessionID(token), Created: m.now()}
}

func sessionID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// One derivation at a time: parallel logins must not load every core of the host.
func (m *Manager) key(password string, salt []byte, iter int) ([]byte, error) {
	m.hashing.Lock()
	defer m.hashing.Unlock()
	return pbkdf2.Key(sha256.New, password, salt, iter, sha256.Size)
}

func (m *Manager) derive(password string) (string, error) {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key, err := m.key(password, salt, m.iter)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", m.iter, b64(salt), b64(key)), nil
}

func (m *Manager) matches(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" || utf8.RuneCountInString(password) > MaxPassword {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := m.key(password, salt, iter)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
