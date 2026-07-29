package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestFixedWindowRateLimiterRejectsRequestsOverLimit(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	limiter := newFixedWindowRateLimiter(nil)
	limiter.now = func() time.Time { return now }

	if allowed, _ := limiter.allow("client:route", 1, time.Minute); !allowed {
		t.Fatalf("first request was rejected")
	}
	if allowed, retryAfter := limiter.allow("client:route", 1, time.Minute); allowed || retryAfter <= 0 {
		t.Fatalf("second request allowed=%v retryAfter=%v, want rejected with retry", allowed, retryAfter)
	}

	now = now.Add(time.Minute)
	if allowed, _ := limiter.allow("client:route", 1, time.Minute); !allowed {
		t.Fatalf("request after window reset was rejected")
	}
}

func TestRateLimitMiddlewareReturnsJSONError(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	limiter := newFixedWindowRateLimiter(nil)
	limiter.now = func() time.Time { return now }
	handler := withRateLimit(limiter, "test", 1, time.Minute, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/", nil))
	if first.Code != http.StatusNoContent {
		t.Fatalf("first status = %d, want %d", first.Code, http.StatusNoContent)
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/", nil))
	assertJSONError(t, second, http.StatusTooManyRequests, "rate_limited", "too many requests")
	if second.Header().Get("Retry-After") == "" {
		t.Fatalf("Retry-After header is empty")
	}
}

func TestFixedWindowRateLimiterPrunesExpiredEntries(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	limiter := newFixedWindowRateLimiter(nil)
	limiter.now = func() time.Time { return now }
	limiter.maxEntries = 2

	limiter.allow("client-a", 1, time.Minute)
	limiter.allow("client-b", 1, time.Minute)
	now = now.Add(time.Minute)

	if allowed, _ := limiter.allow("client-c", 1, time.Minute); !allowed {
		t.Fatalf("request was rejected after expired entries should have been pruned")
	}
	if len(limiter.entries) != 1 {
		t.Fatalf("entries = %d, want 1 after pruning", len(limiter.entries))
	}
}

func TestFixedWindowRateLimiterEvictsOldestKeyAtCapacity(t *testing.T) {
	limiter := newFixedWindowRateLimiter(nil)
	limiter.now = func() time.Time { return time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC) }
	limiter.maxEntries = 2

	limiter.allow("client-a", 1, time.Hour)
	limiter.allow("client-b", 1, time.Hour)
	allowed, retryAfter := limiter.allow("client-c", 1, time.Hour)

	if !allowed || retryAfter != 0 {
		t.Fatalf("request allowed=%v retryAfter=%v, want oldest-key eviction", allowed, retryAfter)
	}
	if len(limiter.entries) != 2 {
		t.Fatalf("entries = %d, want hard maximum 2", len(limiter.entries))
	}
}

func TestClientIPUsesForwardedChainOnlyFromTrustedPeer(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.0.2.0/24"),
	}

	t.Run("trusted peer scans right to left", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.4:1234"
		req.Header.Set("X-Forwarded-For", "198.51.100.7, malformed, 192.0.2.8")

		if got := clientIP(req, trusted); got != "198.51.100.7" {
			t.Fatalf("clientIP = %q, want 198.51.100.7", got)
		}
	})

	t.Run("untrusted peer cannot spoof", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		req.Header.Set("X-Forwarded-For", "198.51.100.7")

		if got := clientIP(req, trusted); got != "203.0.113.9" {
			t.Fatalf("clientIP = %q, want immediate peer", got)
		}
	})
}

func TestBookingCreateRateLimitKeyUsesCanonicalEventPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: "/events/intro-call/bookings", want: "booking-create"},
		{path: "/pages/sales/events/intro-call/bookings", want: "booking-create"},
		{path: "/pages/sales/events/intro-call/book", want: "booking-create"},
		{path: "/pages/sales/events/other/book", want: "booking-create"},
	}

	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodPost, tt.path, nil)
		got, ok := bookingCreateRateLimitKey(req)
		if !ok || got != tt.want {
			t.Fatalf("bookingCreateRateLimitKey(%q) = %q, %v, want %q, true", tt.path, got, ok, tt.want)
		}
	}
}
