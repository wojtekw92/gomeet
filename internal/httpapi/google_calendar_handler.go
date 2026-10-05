package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/google"
)

const (
	googleStateCookieName = "gomeet_google_oauth"
	googleCallbackPath    = "/app/google/callback"
)

type googleConnectionRepository interface {
	SaveGoogleConnection(google.Connection) error
	LoadGoogleConnection(hostUserUID string) (google.Connection, bool, error)
	DeleteGoogleConnection(hostUserUID string) error
}

// newGoogleCalendarHandler serves the connect, callback, and disconnect steps
// for writing bookings into the signed-in user's Google Calendar. It expects
// the current user in the request context.
func newGoogleCalendarHandler(repo googleConnectionRepository, oauth google.OAuthConfig, publicURL string, secureCookies bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := auth.CurrentUserFromContext(r.Context())
		if !ok || !oauth.Configured() {
			http.NotFound(w, r)
			return
		}

		switch {
		case r.URL.Path == "/app/google/connect" && r.Method == http.MethodGet:
			handleGoogleConnect(w, r, oauth, publicURL, secureCookies)
		case r.URL.Path == googleCallbackPath && r.Method == http.MethodGet:
			handleGoogleCallback(w, r, repo, oauth, publicURL, secureCookies, user)
		case r.URL.Path == "/app/google/disconnect" && r.Method == http.MethodPost:
			handleGoogleDisconnect(w, r, repo, oauth, user)
		default:
			http.NotFound(w, r)
		}
	})
}

func handleGoogleConnect(w http.ResponseWriter, r *http.Request, oauth google.OAuthConfig, publicURL string, secureCookies bool) {
	workspace := workspaceSlugOrDefault(r.URL.Query().Get("workspace"))
	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		http.Error(w, "could not start google sign-in", http.StatusInternalServerError)
		return
	}
	state := base64.RawURLEncoding.EncodeToString(stateBytes)

	http.SetCookie(w, &http.Cookie{
		Name:     googleStateCookieName,
		Value:    state + "|" + workspace,
		Path:     "/app/google",
		MaxAge:   int((10 * time.Minute).Seconds()),
		HttpOnly: true,
		Secure:   secureCookies,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, oauth.AuthCodeURL(googleRedirectURL(r, publicURL), state), http.StatusSeeOther)
}

func handleGoogleCallback(w http.ResponseWriter, r *http.Request, repo googleConnectionRepository, oauth google.OAuthConfig, publicURL string, secureCookies bool, user auth.CurrentUser) {
	http.SetCookie(w, &http.Cookie{Name: googleStateCookieName, Value: "", Path: "/app/google", MaxAge: -1, HttpOnly: true, Secure: secureCookies, SameSite: http.SameSiteLaxMode})

	workspace := "default"
	expectedState := ""
	if cookie, err := r.Cookie(googleStateCookieName); err == nil {
		state, slug, _ := strings.Cut(cookie.Value, "|")
		expectedState = state
		workspace = workspaceSlugOrDefault(slug)
	}
	query := r.URL.Query()
	if query.Get("error") != "" {
		redirectToWorkspaceCalendar(w, r, workspace, "denied")
		return
	}
	if expectedState == "" || subtle.ConstantTimeCompare([]byte(expectedState), []byte(query.Get("state"))) != 1 {
		log.Printf("google calendar callback: state mismatch for user %s", user.UID)
		redirectToWorkspaceCalendar(w, r, workspace, "error")
		return
	}

	now := time.Now().UTC()
	token, err := oauth.Exchange(r.Context(), googleRedirectURL(r, publicURL), query.Get("code"), now)
	if err != nil {
		log.Printf("google calendar callback for user %s: %v", user.UID, err)
		redirectToWorkspaceCalendar(w, r, workspace, "error")
		return
	}
	err = repo.SaveGoogleConnection(google.Connection{
		HostUserUID:          user.UID,
		GoogleEmail:          token.Email,
		CalendarID:           "primary",
		RefreshToken:         token.RefreshToken,
		AccessToken:          token.AccessToken,
		AccessTokenExpiresAt: token.Expiry,
		ConnectedAt:          now,
	})
	if err != nil {
		log.Printf("google calendar callback for user %s: %v", user.UID, err)
		redirectToWorkspaceCalendar(w, r, workspace, "error")
		return
	}
	redirectToWorkspaceCalendar(w, r, workspace, "connected")
}

func handleGoogleDisconnect(w http.ResponseWriter, r *http.Request, repo googleConnectionRepository, oauth google.OAuthConfig, user auth.CurrentUser) {
	workspace := workspaceSlugOrDefault(r.FormValue("workspace"))
	connection, ok, err := repo.LoadGoogleConnection(user.UID)
	if err != nil {
		http.Error(w, "could not load google calendar connection", http.StatusInternalServerError)
		return
	}
	if err := repo.DeleteGoogleConnection(user.UID); err != nil {
		http.Error(w, "could not disconnect google calendar", http.StatusInternalServerError)
		return
	}
	if ok {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		if err := oauth.Revoke(ctx, connection.RefreshToken); err != nil {
			log.Printf("revoke google calendar grant for user %s: %v", user.UID, err)
		}
		cancel()
	}
	redirectToWorkspaceCalendar(w, r, workspace, "disconnected")
}

func redirectToWorkspaceCalendar(w http.ResponseWriter, r *http.Request, workspace, result string) {
	http.Redirect(w, r, "/app/pages/"+url.PathEscape(workspace)+"/workspace?google="+result+"#calendar-sync", http.StatusSeeOther)
}

func googleRedirectURL(r *http.Request, publicURL string) string {
	if base := strings.TrimRight(strings.TrimSpace(publicURL), "/"); base != "" {
		return base + googleCallbackPath
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + googleCallbackPath
}

func workspaceSlugOrDefault(slug string) string {
	slug = strings.TrimSpace(slug)
	if slug == "" || len(slug) > 100 {
		return "default"
	}
	for _, r := range slug {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return "default"
		}
	}
	return slug
}
