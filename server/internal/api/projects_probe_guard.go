package api

import (
	"sync"
	"time"
)

const (
	defaultProbeMaxGlobalInFlight  = 16
	defaultProbeMaxPerUserInFlight = 2
	defaultProbeMaxPerUserWindow   = 20
	defaultProbeWindow             = time.Minute
)

// gitProbeLimiter bounds how often people can make this server ask Git hosts about addresses, with per-principal
// concurrency, global concurrency, and sliding-window per-principal rate limits (M2).
type gitProbeLimiter struct {
	mu             sync.Mutex
	maxGlobal      int
	maxPerUser     int
	maxPerWindow   int
	window         time.Duration
	now            func() time.Time
	globalInFlight int
	userInFlight   map[string]int
	userHits       map[string][]time.Time
}

func (s *Server) getProbeLimiter() *gitProbeLimiter {
	s.probeLimiterMu.Lock()
	defer s.probeLimiterMu.Unlock()
	if s.probeLimiter == nil {
		s.probeLimiter = newGitProbeLimiter()
	}
	return s.probeLimiter
}

func newGitProbeLimiter() *gitProbeLimiter {
	return &gitProbeLimiter{
		maxGlobal:    defaultProbeMaxGlobalInFlight,
		maxPerUser:   defaultProbeMaxPerUserInFlight,
		maxPerWindow: defaultProbeMaxPerUserWindow,
		window:       defaultProbeWindow,
		now:          time.Now,
		userInFlight: make(map[string]int),
		userHits:     make(map[string][]time.Time),
	}
}

// acquire reserves a probe slot for principalKey. When ok is false, retryAfterSec gives a safe
// positive Retry-After duration in seconds and reason explains the saturation cause.
func (l *gitProbeLimiter) acquire(principalKey string) (release func(), retryAfterSec int, reason string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-l.window)

	// Opportunistically prune stale entries when the map grows.
	if len(l.userHits) > 512 {
		for k, times := range l.userHits {
			kept := pruneTimes(times, cutoff)
			if len(kept) == 0 {
				delete(l.userHits, k)
			} else {
				l.userHits[k] = kept
			}
		}
	}

	if l.globalInFlight >= l.maxGlobal {
		return nil, 2, "too many repository probes in progress; try again shortly", false
	}
	if l.userInFlight[principalKey] >= l.maxPerUser {
		return nil, 1, "too many concurrent repository probes for your session; wait a moment and retry", false
	}

	hits := pruneTimes(l.userHits[principalKey], cutoff)
	if len(hits) >= l.maxPerWindow {
		l.userHits[principalKey] = hits
		wait := int(hits[0].Add(l.window).Sub(now).Seconds()) + 1
		if wait < 1 {
			wait = 1
		}
		return nil, wait, "repository probe rate limit exceeded; try again shortly", false
	}

	l.userHits[principalKey] = append(hits, now)
	l.globalInFlight++
	l.userInFlight[principalKey]++

	var once sync.Once
	release = func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.globalInFlight > 0 {
				l.globalInFlight--
			}
			if cur := l.userInFlight[principalKey]; cur <= 1 {
				delete(l.userInFlight, principalKey)
			} else {
				l.userInFlight[principalKey] = cur - 1
			}
		})
	}
	return release, 0, "", true
}

func pruneTimes(in []time.Time, cutoff time.Time) []time.Time {
	if len(in) == 0 {
		return nil
	}
	i := 0
	for i < len(in) && !in[i].After(cutoff) {
		i++
	}
	if i == 0 {
		return in
	}
	if i >= len(in) {
		return nil
	}
	out := make([]time.Time, len(in)-i)
	copy(out, in[i:])
	return out
}
