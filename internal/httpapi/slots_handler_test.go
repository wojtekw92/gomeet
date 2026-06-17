package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSlotHandlerReturnsGeneratedSlots(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	want := `{"slots":[{"start":"2026-01-12T09:00:00+01:00","end":"2026-01-12T09:30:00+01:00"},{"start":"2026-01-12T09:30:00+01:00","end":"2026-01-12T10:00:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestSlotHandlerExcludesBusyWindows(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:30"}
		],
		"busy": [
			{"start": "2026-01-12T09:30:00+01:00", "end": "2026-01-12T10:00:00+01:00"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	want := `{"slots":[{"start":"2026-01-12T09:00:00+01:00","end":"2026-01-12T09:30:00+01:00"},{"start":"2026-01-12T10:00:00+01:00","end":"2026-01-12T10:30:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestSlotHandlerAppliesBuffersAroundBusyWindows(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"buffer_before_minutes": 15,
		"buffer_after_minutes": 15,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "11:00"}
		],
		"busy": [
			{"start": "2026-01-12T10:00:00+01:00", "end": "2026-01-12T10:30:00+01:00"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	want := `{"slots":[{"start":"2026-01-12T09:00:00+01:00","end":"2026-01-12T09:30:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestSlotHandlerExcludesUnavailableExceptions(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:30"}
		],
		"exceptions": [
			{"date": "2026-01-12", "start": "09:30", "end": "10:00", "type": "unavailable"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	want := `{"slots":[{"start":"2026-01-12T09:00:00+01:00","end":"2026-01-12T09:30:00+01:00"},{"start":"2026-01-12T10:00:00+01:00","end":"2026-01-12T10:30:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestSlotHandlerAllowsOmittedNoticeAndFutureLimits(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	want := `{"slots":[{"start":"2026-01-12T09:00:00+01:00","end":"2026-01-12T09:30:00+01:00"},{"start":"2026-01-12T09:30:00+01:00","end":"2026-01-12T10:00:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestSlotHandlerRejectsUnknownJSONFields(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"unexpected": true,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "unknown field") {
		t.Fatalf("body = %q, want it to contain %q", recorder.Body.String(), "unknown field")
	}
}

func TestSlotHandlerRejectsTrailingJSON(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	} {}`)
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "unexpected extra JSON") {
		t.Fatalf("body = %q, want it to contain %q", recorder.Body.String(), "unexpected extra JSON")
	}
}

func TestSlotHandlerRejectsOversizedJSONBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/slots", strings.NewReader(strings.Repeat("x", maxJSONBodyBytes+1)))
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestSlotHandlerReturnsServerErrorForRepositoryFailure(t *testing.T) {
	body := strings.NewReader(`{
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`)
	repo := &recordingBookingRepository{busyErr: errors.New("database unavailable")}
	req := httptest.NewRequest(http.MethodPost, "/slots", body)
	recorder := httptest.NewRecorder()

	NewSlotHandler(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusInternalServerError, recorder.Body.String())
	}
}

func TestSlotHandlerMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/slots", nil)
	recorder := httptest.NewRecorder()

	NewSlotHandler().ServeHTTP(recorder, req)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodPost)
	}
}
