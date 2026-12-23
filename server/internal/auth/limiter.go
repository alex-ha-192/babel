package auth

import (
	"sync"
	"time"
)

const (
	freeFailures   = 5
	maxBlock       = 15 * time.Minute
	globalFailures = 30 // per minute
	maxTracked     = 4096
)

type attempts struct {
	fails, inflight int
	until, last     time.Time
}

// limiter slows down guessing of passwords and codes (S-4). Attempts that are
// still being checked count, so parallel requests can't get past it.
type limiter struct {
	mu       sync.Mutex
	now      func() time.Time
	byAddr   map[string]*attempts
	recent   []time.Time // failures in the last minute
	inflight int
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, byAddr: map[string]*attempts{}}
}

// begin reserves one attempt, or says how long to wait.
func (l *limiter) begin(addr string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for len(l.recent) > 0 && now.Sub(l.recent[0]) >= time.Minute {
		l.recent = l.recent[1:]
	}
	if len(l.recent) >= globalFailures {
		return time.Minute - now.Sub(l.recent[0]), false
	}
	if len(l.recent)+l.inflight >= globalFailures {
		return time.Second, false
	}
	a := l.byAddr[addr]
	if a == nil {
		l.prune(now)
		a = &attempts{}
		l.byAddr[addr] = a
	}
	if now.Before(a.until) {
		return a.until.Sub(now), false
	}
	// Below the threshold, at most five outcomes can be pending; above it, one.
	if a.inflight > 0 && a.fails+a.inflight >= freeFailures {
		return time.Second, false
	}
	a.inflight++
	a.last = now
	l.inflight++
	return 0, true
}

type outcome int

const (
	succeeded outcome = iota
	failed
	abandoned // never checked, for example because the server was busy
)

func (l *limiter) end(addr string, o outcome) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.inflight--
	a := l.byAddr[addr]
	if a == nil {
		return
	}
	a.inflight--
	now := l.now()
	switch o {
	case succeeded:
		a.fails, a.until = 0, time.Time{}
	case failed:
		a.fails++
		a.last = now
		l.recent = append(l.recent, now)
		if a.fails >= freeFailures {
			d := time.Second << min(a.fails-freeFailures, 10)
			a.until = now.Add(min(d, maxBlock))
		}
	}
}

// prune keeps the table small. Callers hold the lock.
func (l *limiter) prune(now time.Time) {
	if len(l.byAddr) < maxTracked {
		return
	}
	for k, a := range l.byAddr {
		if a.inflight == 0 && now.Sub(a.last) > maxBlock && now.After(a.until) {
			delete(l.byAddr, k)
		}
	}
	// Still full: the global limit protects us, so forget idle addresses.
	for k, a := range l.byAddr {
		if len(l.byAddr) < maxTracked {
			break
		}
		if a.inflight == 0 {
			delete(l.byAddr, k)
		}
	}
}
