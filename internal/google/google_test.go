package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gomeet/internal/calendarwrite"
)

func TestAuthCodeURLRequestsOfflineCalendarEventsAccess(t *testing.T) {
	config := OAuthConfig{ClientID: "client-1", ClientSecret: "secret"}

	got, err := url.Parse(config.AuthCodeURL("https://meet.example.com/app/google/callback", "state-1"))
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}

	query := got.Query()
	want := map[string]string{
		"client_id":     "client-1",
		"redirect_uri":  "https://meet.example.com/app/google/callback",
		"response_type": "code",
		"access_type":   "offline",
		"prompt":        "consent",
		"state":         "state-1",
	}
	for key, value := range want {
		if query.Get(key) != value {
			t.Fatalf("%s = %q, want %q", key, query.Get(key), value)
		}
	}
	if !strings.Contains(query.Get("scope"), "https://www.googleapis.com/auth/calendar.events") {
		t.Fatalf("scope = %q, want calendar.events", query.Get("scope"))
	}
}

func TestExchangeReturnsTokensAndEmail(t *testing.T) {
	now := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code-1" || r.Form.Get("client_secret") != "secret" {
			t.Fatalf("unexpected form: %v", r.Form)
		}
		writeJSON(w, map[string]any{
			"access_token":  "access-1",
			"refresh_token": "refresh-1",
			"expires_in":    3600,
			"id_token":      fakeIDToken("host@example.com"),
		})
	}))
	defer server.Close()
	config := OAuthConfig{ClientID: "client-1", ClientSecret: "secret", TokenURL: server.URL}

	token, err := config.Exchange(context.Background(), "https://meet.example.com/app/google/callback", "code-1", now)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}

	if token.AccessToken != "access-1" || token.RefreshToken != "refresh-1" || token.Email != "host@example.com" {
		t.Fatalf("token = %+v", token)
	}
	if !token.Expiry.Equal(now.Add(time.Hour)) {
		t.Fatalf("expiry = %v, want %v", token.Expiry, now.Add(time.Hour))
	}
}

func TestRefreshReportsRevokedAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "invalid_grant"})
	}))
	defer server.Close()
	config := OAuthConfig{ClientID: "client-1", ClientSecret: "secret", TokenURL: server.URL}

	_, err := config.Refresh(context.Background(), "refresh-1", time.Now())

	if !errors.Is(err, ErrRevoked) {
		t.Fatalf("err = %v, want ErrRevoked", err)
	}
}

func TestPutEventUpdatesExistingEvent(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/calendars/primary/events/gomeetabc" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("sendUpdates") != "none" {
			t.Fatalf("sendUpdates = %q, want none", r.URL.Query().Get("sendUpdates"))
		}
		if r.Header.Get("Authorization") != "Bearer access-1" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		writeJSON(w, map[string]any{"id": "gomeetabc"})
	}))
	defer server.Close()
	client := CalendarClient{BaseURL: server.URL}

	err := client.PutEvent(context.Background(), "access-1", "primary", testEvent())
	if err != nil {
		t.Fatalf("put event: %v", err)
	}

	if gotBody["summary"] != "Intro call: Ada Lovelace" || gotBody["status"] != "confirmed" {
		t.Fatalf("body = %v", gotBody)
	}
	start := gotBody["start"].(map[string]any)
	if start["dateTime"] != "2026-10-06T09:00:00Z" {
		t.Fatalf("start = %v", start)
	}
	if _, ok := gotBody["attendees"]; ok {
		t.Fatalf("event must not invite attendees: %v", gotBody)
	}
}

func TestPutEventInsertsWhenEventDoesNotExist(t *testing.T) {
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusNotFound)
			writeJSON(w, map[string]any{"error": map[string]any{"message": "Not Found"}})
			return
		}
		writeJSON(w, map[string]any{"id": "gomeetabc"})
	}))
	defer server.Close()
	client := CalendarClient{BaseURL: server.URL}

	if err := client.PutEvent(context.Background(), "access-1", "primary", testEvent()); err != nil {
		t.Fatalf("put event: %v", err)
	}

	want := []string{"PUT /calendars/primary/events/gomeetabc", "POST /calendars/primary/events"}
	if strings.Join(methods, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want %v", methods, want)
	}
}

func TestDeleteEventTreatsMissingEventAsDeleted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	}))
	defer server.Close()
	client := CalendarClient{BaseURL: server.URL}

	if err := client.DeleteEvent(context.Background(), "access-1", "primary", "gomeetabc"); err != nil {
		t.Fatalf("delete event: %v", err)
	}
}

func TestAPIErrorsIncludeStatusAndMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(w, map[string]any{"error": map[string]any{"message": "Insufficient Permission"}})
	}))
	defer server.Close()
	client := CalendarClient{BaseURL: server.URL}

	err := client.DeleteEvent(context.Background(), "access-1", "primary", "gomeetabc")

	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "Insufficient Permission") {
		t.Fatalf("err = %v", err)
	}
}

func testEvent() calendarwrite.Event {
	return calendarwrite.Event{
		ID:         "gomeetabc",
		Summary:    "Intro call: Ada Lovelace",
		BookingUID: "booking-1",
		Start:      time.Date(2026, 10, 6, 9, 0, 0, 0, time.UTC),
		End:        time.Date(2026, 10, 6, 9, 30, 0, 0, time.UTC),
	}
}

func fakeIDToken(email string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
	return header + "." + payload + ".signature"
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
