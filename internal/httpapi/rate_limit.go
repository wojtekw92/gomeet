package httpapi

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const maxRateLimitEntries = 10_000

type fixedWindowRateLimiter struct {
	mu                sync.Mutex
	now               func() time.Time
	entries           map[string]rateLimitEntry
	maxEntries        int
	nextCleanup       time.Time
	trustedProxyCIDRs []netip.Prefix
}

type rateLimitEntry struct {
	expiresAt time.Time
	count     int
}

func newFixedWindowRateLimiter(trustedProxyCIDRs []netip.Prefix) *fixedWindowRateLimiter {
	return &fixedWindowRateLimiter{
		now:               time.Now,
		entries:           make(map[string]rateLimitEntry),
		maxEntries:        maxRateLimitEntries,
		trustedProxyCIDRs: append([]netip.Prefix(nil), trustedProxyCIDRs...),
	}
}

func (l *fixedWindowRateLimiter) allow(key string, max int, window time.Duration) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if l.nextCleanup.IsZero() || !now.Before(l.nextCleanup) {
		for entryKey, entry := range l.entries {
			if !now.Before(entry.expiresAt) {
				delete(l.entries, entryKey)
			}
		}
		l.nextCleanup = now.Add(time.Minute)
	}

	entry, exists := l.entries[key]
	if !exists {
		if len(l.entries) >= l.maxEntries {
			l.evictEarliestEntry()
		}
		l.entries[key] = rateLimitEntry{expiresAt: now.Add(window), count: 1}
		return true, 0
	}

	if entry.count >= max {
		return false, entry.expiresAt.Sub(now)
	}

	entry.count++
	l.entries[key] = entry
	return true, 0
}

func (l *fixedWindowRateLimiter) evictEarliestEntry() {
	var oldestKey string
	var oldestExpiry time.Time
	for key, entry := range l.entries {
		if oldestKey == "" || entry.expiresAt.Before(oldestExpiry) {
			oldestKey = key
			oldestExpiry = entry.expiresAt
		}
	}
	if oldestKey != "" {
		delete(l.entries, oldestKey)
	}
}

func withRateLimit(limiter *fixedWindowRateLimiter, routeKey string, max int, window time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowRequest(w, r, limiter, routeKey, max, window) {
			return
		}

		next.ServeHTTP(w, r)
	})
}

func withPublicRateLimit(limiter *fixedWindowRateLimiter, routeKey string, max int, window time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bookingKey, ok := bookingCreateRateLimitKey(r); ok {
			if !allowRequest(w, r, limiter, bookingKey, 5, time.Hour) {
				return
			}
		} else if !allowRequest(w, r, limiter, routeKey, max, window) {
			return
		}

		next.ServeHTTP(w, r)
	})
}

func allowRequest(w http.ResponseWriter, r *http.Request, limiter *fixedWindowRateLimiter, routeKey string, max int, window time.Duration) bool {
	allowed, retryAfter := limiter.allow(limiter.rateLimitKey(routeKey, r), max, window)
	if allowed {
		return true
	}

	w.Header().Set("Retry-After", fmt.Sprintf("%.0f", math.Ceil(retryAfter.Seconds())))
	writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
	return false
}

func (l *fixedWindowRateLimiter) rateLimitKey(routeKey string, r *http.Request) string {
	return clientIP(r, l.trustedProxyCIDRs) + ":" + routeKey
}

func bookingCreateRateLimitKey(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		return "", false
	}
	if _, action, ok := eventPath(r.URL.Path); ok && action == "bookings" {
		return "booking-create", true
	}
	if _, _, action, ok := pageEventPath(r.URL.Path); ok && (action == "bookings" || action == "book") {
		return "booking-create", true
	}
	return "", false
}

func clientIP(r *http.Request, trustedProxyCIDRs []netip.Prefix) string {
	peer, ok := parseRemoteAddr(r.RemoteAddr)
	if !ok {
		if r.RemoteAddr != "" {
			return r.RemoteAddr
		}
		return "unknown"
	}
	if !trustedProxy(peer, trustedProxyCIDRs) {
		return peer.String()
	}

	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(forwarded) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(forwarded[i]))
		if err != nil {
			continue
		}
		addr = addr.Unmap()
		if !trustedProxy(addr, trustedProxyCIDRs) {
			return addr.String()
		}
	}

	return peer.String()
}

func parseRemoteAddr(remoteAddr string) (netip.Addr, bool) {
	if addrPort, err := netip.ParseAddrPort(remoteAddr); err == nil {
		return addrPort.Addr().Unmap(), true
	}
	addr, err := netip.ParseAddr(remoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func trustedProxy(addr netip.Addr, trustedProxyCIDRs []netip.Prefix) bool {
	for _, prefix := range trustedProxyCIDRs {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}
