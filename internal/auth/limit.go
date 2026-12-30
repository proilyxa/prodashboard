package auth

import (
	"sync"
	"time"
)

const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
	maxTracked    = 1000
)

type limiter struct {
	mu   sync.Mutex
	now  func() time.Time
	seen map[string]failures
}

type failures struct {
	n     int
	since time.Time
}

func newLimiter() *limiter {
	return &limiter{now: time.Now, seen: map[string]failures{}}
}

// Counts the attempt before the password is checked, so parallel guesses cannot slip past the limit.
func (l *limiter) take(ip string) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := l.seen[ip]
	if now.Sub(f.since) >= failureWindow {
		f = failures{since: now}
	}
	if f.n >= maxFailures {
		return f.since.Add(failureWindow).Sub(now)
	}
	if _, known := l.seen[ip]; !known && len(l.seen) >= maxTracked {
		l.evict(now)
	}
	f.n++
	l.seen[ip] = f
	return 0
}

func (l *limiter) evict(now time.Time) {
	oldest, at := "", now
	for ip, f := range l.seen {
		if now.Sub(f.since) >= failureWindow {
			delete(l.seen, ip)
		} else if oldest == "" || f.since.Before(at) {
			oldest, at = ip, f.since
		}
	}
	if len(l.seen) >= maxTracked {
		delete(l.seen, oldest)
	}
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, ip)
}
