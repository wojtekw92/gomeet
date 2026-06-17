package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFixedWindowRateLimiterRejectsRequestsOverLimit(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	limiter := newFixedWindowRateLimiter()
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
	limiter := newFixedWindowRateLimiter()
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
