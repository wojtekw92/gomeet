package google

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/calendarwrite"
)

var writerNow = time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)

func TestWriterPutsConfirmedBookingAndRecordsSuccess(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.Header.Get("Authorization"))
		writeJSON(w, map[string]any{"id": "x"})
	}))
	defer server.Close()
	repo := &fakeWriterRepo{
		connections: []Connection{{HostUserUID: "host-1", RefreshToken: "refresh-1", AccessToken: "access-1", AccessTokenExpiresAt: writerNow.Add(time.Hour), CalendarID: "primary"}},
		writes:      []calendarwrite.BookingWrite{confirmedWrite()},
	}
	writer := Writer{Repo: repo, Calendar: CalendarClient{BaseURL: server.URL}}

	if err := writer.Run(context.Background(), writerNow); err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(requests) != 1 || requests[0] != "PUT Bearer access-1" {
		t.Fatalf("requests = %v", requests)
	}
	if len(repo.successes) != 1 || !repo.successes[0].Present {
		t.Fatalf("successes = %+v", repo.successes)
	}
	if repo.connectionErrors["host-1"] != "" {
		t.Fatalf("connection error = %q, want cleared", repo.connectionErrors["host-1"])
	}
}

func TestWriterRefreshesExpiredAccessToken(t *testing.T) {
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"access_token": "access-2", "expires_in": 3600})
	}))
	defer tokenServer.Close()
	var authorization string
	calendarServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		writeJSON(w, map[string]any{"id": "x"})
	}))
	defer calendarServer.Close()
	repo := &fakeWriterRepo{
		connections: []Connection{{HostUserUID: "host-1", RefreshToken: "refresh-1", AccessToken: "old", AccessTokenExpiresAt: writerNow.Add(-time.Minute), CalendarID: "primary"}},
		writes:      []calendarwrite.BookingWrite{confirmedWrite()},
	}
	writer := Writer{Repo: repo, OAuth: OAuthConfig{TokenURL: tokenServer.URL}, Calendar: CalendarClient{BaseURL: calendarServer.URL}}

	if err := writer.Run(context.Background(), writerNow); err != nil {
		t.Fatalf("run: %v", err)
	}

	if authorization != "Bearer access-2" {
		t.Fatalf("authorization = %q, want refreshed token", authorization)
	}
	if repo.savedAccessTokens["host-1"] != "access-2" {
		t.Fatalf("saved access token = %q", repo.savedAccessTokens["host-1"])
	}
}

func TestWriterRecordsRevokedConnectionWithoutWriting(t *testing.T) {
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"error": "invalid_grant"})
	}))
	defer tokenServer.Close()
	repo := &fakeWriterRepo{
		connections: []Connection{{HostUserUID: "host-1", RefreshToken: "refresh-1", CalendarID: "primary"}},
		writes:      []calendarwrite.BookingWrite{confirmedWrite()},
	}
	writer := Writer{Repo: repo, OAuth: OAuthConfig{TokenURL: tokenServer.URL}}

	err := writer.Run(context.Background(), writerNow)

	if !errors.Is(err, ErrRevoked) {
		t.Fatalf("err = %v, want ErrRevoked", err)
	}
	if !strings.Contains(repo.connectionErrors["host-1"], "Reconnect") {
		t.Fatalf("connection error = %q", repo.connectionErrors["host-1"])
	}
	if len(repo.successes)+len(repo.failures) != 0 {
		t.Fatalf("no booking writes expected, got successes=%v failures=%v", repo.successes, repo.failures)
	}
}

func TestWriterBacksOffFailedWrites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	write := confirmedWrite()
	write.Synced.Attempts = 2
	repo := &fakeWriterRepo{
		connections: []Connection{{HostUserUID: "host-1", RefreshToken: "refresh-1", AccessToken: "access-1", AccessTokenExpiresAt: writerNow.Add(time.Hour), CalendarID: "primary"}},
		writes:      []calendarwrite.BookingWrite{write},
	}
	writer := Writer{Repo: repo, Calendar: CalendarClient{BaseURL: server.URL}}

	if err := writer.Run(context.Background(), writerNow); err == nil {
		t.Fatalf("run error = nil, want write failure")
	}

	if len(repo.failures) != 1 {
		t.Fatalf("failures = %+v", repo.failures)
	}
	if want := writerNow.Add(4 * time.Minute); !repo.failures[0].NextAttemptAt.Equal(want) {
		t.Fatalf("next attempt = %v, want %v", repo.failures[0].NextAttemptAt, want)
	}
	if repo.connectionErrors["host-1"] == "" {
		t.Fatalf("connection error should describe the failed write")
	}
}

func confirmedWrite() calendarwrite.BookingWrite {
	start := writerNow.Add(24 * time.Hour)
	return calendarwrite.BookingWrite{
		BookingUID:    "booking-1",
		HostUserUID:   "host-1",
		Status:        "confirmed",
		EventName:     "Intro call",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
	}
}

type fakeWriterRepo struct {
	connections       []Connection
	writes            []calendarwrite.BookingWrite
	successes         []calendarwrite.WriteSuccess
	failures          []calendarwrite.WriteFailure
	savedAccessTokens map[string]string
	connectionErrors  map[string]string
}

func (r *fakeWriterRepo) ListGoogleConnections() ([]Connection, error) {
	return r.connections, nil
}

func (r *fakeWriterRepo) SaveGoogleAccessToken(hostUserUID, accessToken string, expiresAt time.Time) error {
	if r.savedAccessTokens == nil {
		r.savedAccessTokens = map[string]string{}
	}
	r.savedAccessTokens[hostUserUID] = accessToken
	return nil
}

func (r *fakeWriterRepo) SaveGoogleConnectionResult(hostUserUID, errorText string, at time.Time) error {
	if r.connectionErrors == nil {
		r.connectionErrors = map[string]string{}
	}
	r.connectionErrors[hostUserUID] = errorText
	return nil
}

func (r *fakeWriterRepo) ListBookingWrites(provider, hostUserUID string, endsAfter, now time.Time) ([]calendarwrite.BookingWrite, error) {
	return r.writes, nil
}

func (r *fakeWriterRepo) RecordWriteSuccess(provider string, success calendarwrite.WriteSuccess) error {
	r.successes = append(r.successes, success)
	return nil
}

func (r *fakeWriterRepo) RecordWriteFailure(provider string, failure calendarwrite.WriteFailure) error {
	r.failures = append(r.failures, failure)
	return nil
}
