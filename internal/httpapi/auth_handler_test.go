package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gomeet/internal/auth"
)

func TestSetupAvailableOnlyWhenNoAdminExists(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	req := httptest.NewRequest(http.MethodGet, "/setup", nil)
	recorder := httptest.NewRecorder()

	newSetupHandler(repo, false).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	for _, want := range []string{"Create the first admin", "land in the default workspace", "create and test your first booking link"} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Fatalf("body missing %q: %s", want, recorder.Body.String())
		}
	}
}

func TestSetupDisabledAfterAdminExists(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 1, adminCountSet: true}
	req := httptest.NewRequest(http.MethodGet, "/setup", nil)
	recorder := httptest.NewRecorder()

	newSetupHandler(repo, false).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestSetupSuccessCreatesSecureSessionCookieWhenConfigured(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	form := url.Values{"email": {"admin@example.com"}, "name": {"Admin"}, "password": {"secret12"}}
	req := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newSetupHandler(repo, true).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	assertSessionCookie(t, recorder, false, true)
}

func TestSetupRejectsShortPassword(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	form := url.Values{"email": {"admin@example.com"}, "name": {"Admin"}, "password": {"short"}}
	req := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newSetupHandler(repo, true).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if !strings.Contains(recorder.Body.String(), "Password must be at least 8 characters.") {
		t.Fatalf("body missing password length error: %s", recorder.Body.String())
	}
}

func TestLoginSuccessCreatesSessionCookie(t *testing.T) {
	repo := &recordingBookingRepository{}
	form := url.Values{"email": {"admin@example.com"}, "password": {"secret"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if got := recorder.Header().Get("Location"); got != "/app/pages/default/workspace" {
		t.Fatalf("Location = %q, want default workspace", got)
	}
	assertSessionCookie(t, recorder, false, false)
	if len(repo.sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(repo.sessions))
	}
}

func TestLoginMemberDefaultsToFirstAccessibleWorkspace(t *testing.T) {
	hash, err := auth.HashPassword("secret")
	if err != nil {
		t.Fatalf("HashPassword returned error: %v", err)
	}
	repo := &workspaceRedirectRepository{
		recordingBookingRepository: &recordingBookingRepository{},
		loginUser:                  auth.CurrentUser{ID: 2, Email: "member@example.com", Name: "Member", PasswordHash: hash},
		firstPageSlug:              "support",
	}
	form := url.Values{"email": {"member@example.com"}, "password": {"secret"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if got := recorder.Header().Get("Location"); got != "/app/pages/support/workspace" {
		t.Fatalf("Location = %q, want member workspace", got)
	}
}

func TestLoginRedirectsAuthenticatedMemberToFirstAccessibleWorkspace(t *testing.T) {
	repo := &workspaceRedirectRepository{recordingBookingRepository: &recordingBookingRepository{}, firstPageSlug: "support"}
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	addMemberSession(req, repo.recordingBookingRepository)
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if got := recorder.Header().Get("Location"); got != "/app/pages/support/workspace" {
		t.Fatalf("Location = %q, want member workspace", got)
	}
}

func TestLoginMemberWithoutWorkspaceShowsAssignmentMessage(t *testing.T) {
	hash, err := auth.HashPassword("secret")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	repo := &workspaceRedirectRepository{
		recordingBookingRepository: &recordingBookingRepository{},
		loginUser:                  auth.CurrentUser{ID: 2, Email: "member@example.com", Name: "Member", PasswordHash: hash},
	}
	form := url.Values{"email": {"member@example.com"}, "password": {"secret"}}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther || recorder.Header().Get("Location") != "/login?workspace=missing" {
		t.Fatalf("status/location = %d/%q, want workspace message redirect", recorder.Code, recorder.Header().Get("Location"))
	}
	messageRecorder := httptest.NewRecorder()
	newLoginHandler(repo, RouterConfig{}).ServeHTTP(messageRecorder, httptest.NewRequest(http.MethodGet, "/login?workspace=missing", nil))
	if messageRecorder.Code != http.StatusOK || !strings.Contains(messageRecorder.Body.String(), "No workspace is assigned to this account") {
		t.Fatalf("message status/body = %d/%s", messageRecorder.Code, messageRecorder.Body.String())
	}
}

func TestLoginFailureDoesNotCreateSession(t *testing.T) {
	repo := &recordingBookingRepository{}
	form := url.Values{"email": {"admin@example.com"}, "password": {"wrong"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
	if len(repo.sessions) != 0 {
		t.Fatalf("sessions = %d, want 0", len(repo.sessions))
	}
	if len(recorder.Result().Cookies()) != 0 {
		t.Fatalf("cookies = %#v, want none", recorder.Result().Cookies())
	}
}

func TestLoginSanitizesNextRedirect(t *testing.T) {
	tests := []struct {
		name string
		next string
		want string
	}{
		{name: "valid relative", next: "/app/pages/default/workspace?tab=bookings", want: "/app/pages/default/workspace?tab=bookings"},
		{name: "external URL", next: "https://evil.example/app", want: "/app/pages/default/workspace"},
		{name: "protocol relative", next: "//evil.example/app", want: "/app/pages/default/workspace"},
		{name: "backslash authority", next: `/\evil.example/app`, want: "/app/pages/default/workspace"},
		{name: "backslash in path", next: `/app\pages\default\workspace`, want: "/app/pages/default/workspace"},
		{name: "encoded backslash", next: `/%5cevil.example/app`, want: "/app/pages/default/workspace"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordingBookingRepository{}
			form := url.Values{"email": {"admin@example.com"}, "password": {"secret"}}
			req := httptest.NewRequest(http.MethodPost, "/login?next="+url.QueryEscape(tt.next), strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()

			newLoginHandler(repo, RouterConfig{}).ServeHTTP(recorder, req)

			if recorder.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
			}
			if got := recorder.Header().Get("Location"); got != tt.want {
				t.Fatalf("Location = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoginSuccessCreatesSecureSessionCookieWhenConfigured(t *testing.T) {
	repo := &recordingBookingRepository{}
	form := url.Values{"email": {"admin@example.com"}, "password": {"secret"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	newLoginHandler(repo, RouterConfig{SecureCookies: true}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	assertSessionCookie(t, recorder, false, true)
}

func TestLogoutDeletesSessionAndCookie(t *testing.T) {
	repo := &recordingBookingRepository{}
	token := "test-session"
	repo.sessions = map[string]auth.CurrentUser{
		auth.HashSessionToken(token): {ID: 1, Email: "admin@example.com", Name: "Admin", IsAdmin: true},
	}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	recorder := httptest.NewRecorder()

	newLogoutHandler(repo, false).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if got := recorder.Header().Get("Location"); got != "/login" {
		t.Fatalf("Location = %q, want /login", got)
	}
	if len(repo.sessions) != 0 {
		t.Fatalf("sessions = %d, want 0", len(repo.sessions))
	}
	assertSessionCookie(t, recorder, true, false)
}

func TestLogoutDeletesSecureSessionCookieWhenConfigured(t *testing.T) {
	repo := &recordingBookingRepository{}
	token := "test-session"
	repo.sessions = map[string]auth.CurrentUser{
		auth.HashSessionToken(token): {ID: 1, Email: "admin@example.com", Name: "Admin", IsAdmin: true},
	}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	recorder := httptest.NewRecorder()

	newLogoutHandler(repo, true).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	assertSessionCookie(t, recorder, true, true)
}

func assertSessionCookie(t *testing.T, recorder *httptest.ResponseRecorder, deleted bool, secure bool) {
	t.Helper()
	cookies := recorder.Result().Cookies()
	for _, cookie := range cookies {
		if cookie.Name != sessionCookieName {
			continue
		}
		if !cookie.HttpOnly {
			t.Fatalf("session cookie HttpOnly = false, want true")
		}
		if cookie.Path != "/" {
			t.Fatalf("session cookie Path = %q, want /", cookie.Path)
		}
		if cookie.Secure != secure {
			t.Fatalf("session cookie Secure = %t, want %t", cookie.Secure, secure)
		}
		if deleted && cookie.MaxAge != -1 {
			t.Fatalf("deleted session cookie MaxAge = %d, want -1", cookie.MaxAge)
		}
		if !deleted && cookie.Value == "" {
			t.Fatalf("session cookie value is empty")
		}
		if !strings.Contains(recorder.Header().Get("Set-Cookie"), "SameSite=Lax") {
			t.Fatalf("Set-Cookie = %q, want SameSite=Lax", recorder.Header().Get("Set-Cookie"))
		}
		return
	}
	t.Fatalf("session cookie not set; cookies = %#v", cookies)
}

type workspaceRedirectRepository struct {
	*recordingBookingRepository
	loginUser     auth.CurrentUser
	firstPageSlug string
}

func (repo *workspaceRedirectRepository) LoadLoginUserByEmail(email string) (auth.CurrentUser, error) {
	if repo.loginUser.ID != 0 {
		return repo.loginUser, nil
	}
	return repo.recordingBookingRepository.LoadLoginUserByEmail(email)
}

func (repo *workspaceRedirectRepository) FirstAccessiblePageSlug(userID int64) (string, error) {
	return repo.firstPageSlug, nil
}

func (repo *recordingBookingRepository) FirstAccessiblePageSlug(userID int64) (string, error) {
	return "", nil
}
