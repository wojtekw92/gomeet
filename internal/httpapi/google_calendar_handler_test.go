package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/google"
)

func TestGoogleConnectRedirectsToGoogleWithStateCookie(t *testing.T) {
	handler := newGoogleCalendarHandler(&fakeGoogleRepo{}, google.OAuthConfig{ClientID: "client-1", ClientSecret: "secret"}, "https://meet.example.com", true)
	req := signedInRequest(http.MethodGet, "/app/google/connect?workspace=sales", nil)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", recorder.Code)
	}
	location, _ := url.Parse(recorder.Header().Get("Location"))
	if location.Host != "accounts.google.com" || location.Query().Get("redirect_uri") != "https://meet.example.com/app/google/callback" {
		t.Fatalf("location = %s", location)
	}
	cookie := findCookie(recorder, googleStateCookieName)
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.Value != location.Query().Get("state")+"|sales" {
		t.Fatalf("state cookie = %+v, state = %q", cookie, location.Query().Get("state"))
	}
}

func TestGoogleCallbackRejectsMismatchedState(t *testing.T) {
	repo := &fakeGoogleRepo{}
	handler := newGoogleCalendarHandler(repo, google.OAuthConfig{ClientID: "client-1", ClientSecret: "secret"}, "https://meet.example.com", true)
	req := signedInRequest(http.MethodGet, "/app/google/callback?state=attacker&code=code-1", nil)
	req.AddCookie(&http.Cookie{Name: googleStateCookieName, Value: "expected|sales"})
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if !strings.Contains(recorder.Header().Get("Location"), "/app/pages/sales/workspace?google=error") {
		t.Fatalf("location = %q", recorder.Header().Get("Location"))
	}
	if repo.saved.RefreshToken != "" {
		t.Fatalf("connection must not be saved on state mismatch")
	}
}

func TestGoogleCallbackSavesConnectionForSignedInUser(t *testing.T) {
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-1", "refresh_token": "refresh-1", "expires_in": 3600})
	}))
	defer tokenServer.Close()
	repo := &fakeGoogleRepo{}
	handler := newGoogleCalendarHandler(repo, google.OAuthConfig{ClientID: "client-1", ClientSecret: "secret", TokenURL: tokenServer.URL}, "https://meet.example.com", true)
	req := signedInRequest(http.MethodGet, "/app/google/callback?state=expected&code=code-1", nil)
	req.AddCookie(&http.Cookie{Name: googleStateCookieName, Value: "expected|sales"})
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if got := recorder.Header().Get("Location"); got != "/app/pages/sales/workspace?google=connected#calendar-sync" {
		t.Fatalf("location = %q", got)
	}
	if repo.saved.HostUserUID != "user-1" || repo.saved.RefreshToken != "refresh-1" || repo.saved.CalendarID != "primary" {
		t.Fatalf("saved = %+v", repo.saved)
	}
}

func TestGoogleDisconnectDeletesConnection(t *testing.T) {
	repo := &fakeGoogleRepo{}
	handler := newGoogleCalendarHandler(repo, google.OAuthConfig{ClientID: "client-1", ClientSecret: "secret", RevokeURL: "http://127.0.0.1:1/revoke"}, "https://meet.example.com", true)
	req := signedInRequest(http.MethodPost, "/app/google/disconnect", strings.NewReader("workspace=sales"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, req)

	if repo.deleted != "user-1" {
		t.Fatalf("deleted = %q, want user-1", repo.deleted)
	}
	if got := recorder.Header().Get("Location"); got != "/app/pages/sales/workspace?google=disconnected#calendar-sync" {
		t.Fatalf("location = %q", got)
	}
}

func TestGoogleRoutesAreHiddenWhenNotConfigured(t *testing.T) {
	handler := newGoogleCalendarHandler(&fakeGoogleRepo{}, google.OAuthConfig{}, "https://meet.example.com", true)
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, signedInRequest(http.MethodGet, "/app/google/connect", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recorder.Code)
	}
}

func signedInRequest(method, target string, body *strings.Reader) *http.Request {
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, body)
	}
	return req.WithContext(auth.WithCurrentUser(req.Context(), auth.CurrentUser{ID: 1, UID: "user-1", Email: "host@example.com"}))
}

func findCookie(recorder *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

type fakeGoogleRepo struct {
	saved   google.Connection
	deleted string
}

func (r *fakeGoogleRepo) SaveGoogleConnection(connection google.Connection) error {
	r.saved = connection
	return nil
}

func (r *fakeGoogleRepo) LoadGoogleConnection(hostUserUID string) (google.Connection, bool, error) {
	return google.Connection{HostUserUID: hostUserUID, RefreshToken: "refresh-1", ConnectedAt: time.Now()}, true, nil
}

func (r *fakeGoogleRepo) DeleteGoogleConnection(hostUserUID string) error {
	r.deleted = hostUserUID
	return nil
}
