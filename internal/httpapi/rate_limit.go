package httpapi

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"sync"
	"time"
)

type fixedWindowRateLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]rateLimitEntry
}

type rateLimitEntry struct {
	windowStart time.Time
	count       int
}

func newFixedWindowRateLimiter() *fixedWindowRateLimiter {
	return &fixedWindowRateLimiter{
		now:     time.Now,
		entries: make(map[string]rateLimitEntry),
	}
}

func (l *fixedWindowRateLimiter) allow(key string, max int, window time.Duration) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.entries[key]
	if entry.windowStart.IsZero() || now.Sub(entry.windowStart) >= window {
		l.entries[key] = rateLimitEntry{windowStart: now, count: 1}
		return true, 0
	}

	if entry.count >= max {
		return false, window - now.Sub(entry.windowStart)
	}

	entry.count++
	l.entries[key] = entry
	return true, 0
}

func withRateLimit(limiter *fixedWindowRateLimiter, routeKey string, max int, window time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := limiter.allow(rateLimitKey(routeKey, r), max, window)
		if !allowed {
			w.Header().Set("Retry-After", fmt.Sprintf("%.0f", math.Ceil(retryAfter.Seconds())))
			writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func rateLimitKey(routeKey string, r *http.Request) string {
	return clientIP(r) + ":" + routeKey
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}

	return "unknown"
}
