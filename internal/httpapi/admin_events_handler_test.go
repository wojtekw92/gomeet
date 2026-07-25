package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminEventPutThenGetWithSession(t *testing.T) {
	repo := &recordingBookingRepository{}
	router := NewRouter(repo, "secret")

	put := httptest.NewRequest(http.MethodPut, "/admin/events/intro-call", strings.NewReader(validAdminEventJSON("intro-call")))
	addAdminSession(put, repo)
	putRecorder := httptest.NewRecorder()
	router.ServeHTTP(putRecorder, put)
	if putRecorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d, body %s", putRecorder.Code, http.StatusOK, putRecorder.Body.String())
	}

	get := httptest.NewRequest(http.MethodGet, "/admin/events/intro-call", nil)
	addAdminSession(get, repo)
	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, get)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d, body %s", getRecorder.Code, http.StatusOK, getRecorder.Body.String())
	}

	want := `{"event":{"slug":"intro-call","name":"Intro Call","description":"A short discovery call.","location":"Room 4 or https://meet.example.com/intro","timezone":"Europe/Warsaw","duration_minutes":30,"slot_interval_minutes":30,"buffer_before_minutes":0,"buffer_after_minutes":0,"min_notice_minutes":1440,"max_future_minutes":43200,"availability":[{"weekday":"Monday","start":"09:00","end":"10:00"}],"exceptions":[{"date":"2026-07-14","start":"","end":"","type":"unavailable"}]}}` + "\n"
	if getRecorder.Body.String() != want {
		t.Fatalf("GET body = %s, want %s", getRecorder.Body.String(), want)
	}
	if repo.eventConfig.Description != "A short discovery call." || repo.eventConfig.Location != "Room 4 or https://meet.example.com/intro" {
		t.Fatalf("saved event config = %#v", repo.eventConfig)
	}
}

func TestAdminEventPutUsesPathSlugWhenBodySlugOmitted(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPut, "/admin/events/intro-call", strings.NewReader(validAdminEventJSON("")))
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if repo.eventConfig.Slug != "intro-call" {
		t.Fatalf("saved slug = %q, want intro-call", repo.eventConfig.Slug)
	}
}

func TestAdminEventPutAndGetPaidFields(t *testing.T) {
	repo := &recordingBookingRepository{}
	router := NewRouter(repo, "secret")

	put := httptest.NewRequest(http.MethodPut, "/admin/events/paid-call", strings.NewReader(validPaidAdminEventJSON("paid-call")))
	addAdminSession(put, repo)
	putRecorder := httptest.NewRecorder()
	router.ServeHTTP(putRecorder, put)
	if putRecorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want %d, body %s", putRecorder.Code, http.StatusOK, putRecorder.Body.String())
	}
	if !repo.eventConfig.Paid || repo.eventConfig.PriceCents != 5000 || repo.eventConfig.Currency != "PLN" || repo.eventConfig.PaymentTTL.Minutes() != 15 || repo.eventConfig.PaymentInstructions != "Pay by bank transfer after booking." {
		t.Fatalf("saved paid fields = %#v", repo.eventConfig)
	}

	get := httptest.NewRequest(http.MethodGet, "/admin/events/paid-call", nil)
	addAdminSession(get, repo)
	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, get)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d, body %s", getRecorder.Code, http.StatusOK, getRecorder.Body.String())
	}

	var response adminEventResponse
	if err := json.Unmarshal(getRecorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Event.Paid || response.Event.PriceCents != 5000 || response.Event.Currency != "PLN" || response.Event.PaymentTTLMinutes != 15 || response.Event.PaymentInstructions != "Pay by bank transfer after booking." {
		t.Fatalf("response paid fields = %#v", response.Event)
	}
}

func TestAdminEventPutRejectsConflictingBodySlug(t *testing.T) {
	req := httptest.NewRequest(http.MethodPut, "/admin/events/intro-call", strings.NewReader(validAdminEventJSON("other")))
	repo := &recordingBookingRepository{}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	assertJSONError(t, recorder, http.StatusBadRequest, "invalid_request", "event slug conflicts with path")
}

func TestAdminEventRejectsUnauthorizedRequest(t *testing.T) {
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/events/intro-call", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminEventRequiresSession(t *testing.T) {
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/events/intro-call", nil))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminEventWrongMethodIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/admin/events/intro-call", nil)
	repo := &recordingBookingRepository{}
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != "GET, PUT" {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), "GET, PUT")
	}
}

func validAdminEventJSON(slug string) string {
	return `{
		"event": {
			"slug": "` + slug + `",
			"name": "Intro Call",
			"description": "A short discovery call.",
			"location": "Room 4 or https://meet.example.com/intro",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 1440,
			"max_future_minutes": 43200,
			"availability": [{"weekday":"Monday","start":"09:00","end":"10:00"}],
			"exceptions": [{"date":"2026-07-14","start":"","end":"","type":"unavailable"}]
		}
	}`
}

func validPaidAdminEventJSON(slug string) string {
	return `{
		"event": {
			"slug": "` + slug + `",
			"name": "Paid Call",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 1440,
			"max_future_minutes": 43200,
			"paid": true,
			"price_cents": 5000,
			"currency": "PLN",
			"payment_ttl_minutes": 15,
			"payment_instructions": "Pay by bank transfer after booking.",
			"availability": [{"weekday":"Monday","start":"09:00","end":"10:00"}],
			"exceptions": []
		}
	}`
}
