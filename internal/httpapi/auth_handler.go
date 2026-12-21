package httpapi

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/webui"
)

const sessionCookieName = "gomeet_session"
const minPasswordLength = 8

type authRepository interface {
	AdminCount() (int, error)
	BootstrapAdmin(email, name, passwordHash string) (auth.CurrentUser, error)
	LoadLoginUserByEmail(email string) (auth.CurrentUser, error)
	CreateSession(tokenHash string, userID int64, expiresAt time.Time) error
	LoadSession(tokenHash string, now time.Time) (auth.CurrentUser, error)
	DeleteSession(tokenHash string) error
	UserCanAccessPage(userID int64, pageSlug string) (bool, error)
	FirstAccessiblePageSlug(userID int64) (string, error)
}

func newSetupHandler(repo authRepository, secureCookies bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count, err := repo.AdminCount()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if count > 0 {
			http.NotFound(w, r)
			return
		}

		switch r.Method {
		case http.MethodGet:
			_ = webui.SetupPage("").Render(r.Context(), w)
		case http.MethodPost:
			handleSetupPost(w, r, repo, secureCookies)
		default:
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func handleSetupPost(w http.ResponseWriter, r *http.Request, repo authRepository, secureCookies bool) {
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = webui.SetupPage("Invalid form submission.").Render(r.Context(), w)
		return
	}
	password := r.FormValue("password")
	if strings.TrimSpace(r.FormValue("email")) == "" || strings.TrimSpace(r.FormValue("name")) == "" || password == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = webui.SetupPage("Email, name, and password are required.").Render(r.Context(), w)
		return
	}
	if len(password) < minPasswordLength {
		w.WriteHeader(http.StatusBadRequest)
		_ = webui.SetupPage("Password must be at least 8 characters.").Render(r.Context(), w)
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = webui.SetupPage("Could not create admin.").Render(r.Context(), w)
		return
	}
	user, err := repo.BootstrapAdmin(r.FormValue("email"), r.FormValue("name"), hash)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = webui.SetupPage(err.Error()).Render(r.Context(), w)
		return
	}
	if !createBrowserSession(w, repo, user.ID, secureCookies) {
		w.WriteHeader(http.StatusInternalServerError)
		_ = webui.SetupPage("Could not create session.").Render(r.Context(), w)
		return
	}
	http.Redirect(w, r, "/app/pages/default/workspace", http.StatusSeeOther)
}

func newLoginHandler(repo authRepository, config RouterConfig) http.Handler {
	sso := config.Identity != nil
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := safeNext(r.URL.Query().Get("next"))
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("workspace") == "missing" {
				_ = webui.LoginPage("No workspace is assigned to this account. Ask an admin to add one.", "", sso).Render(r.Context(), w)
				return
			}
			if next == "" {
				if user, ok := loadCurrentUser(r, repo); ok {
					workspacePath, err := defaultWorkspacePath(repo, user)
					if err != nil {
						w.WriteHeader(http.StatusInternalServerError)
						_ = webui.LoginPage("Could not determine workspace.", "", sso).Render(r.Context(), w)
						return
					}
					http.Redirect(w, r, workspacePath, http.StatusSeeOther)
					return
				}
			}
			_ = webui.LoginPage("", url.QueryEscape(next), sso).Render(r.Context(), w)
		case http.MethodPost:
			handleLoginPost(w, r, repo, next, config.SecureCookies, sso)
		default:
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func handleLoginPost(w http.ResponseWriter, r *http.Request, repo authRepository, next string, secureCookies, sso bool) {
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = webui.LoginPage("Invalid form submission.", url.QueryEscape(next), sso).Render(r.Context(), w)
		return
	}
	user, err := repo.LoadLoginUserByEmail(r.FormValue("email"))
	if err != nil || !auth.CheckPassword(user.PasswordHash, r.FormValue("password")) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = webui.LoginPage("Invalid email or password.", url.QueryEscape(next), sso).Render(r.Context(), w)
		return
	}
	if next == "" {
		next, err = defaultWorkspacePath(repo, user)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = webui.LoginPage("Could not determine workspace.", "", sso).Render(r.Context(), w)
			return
		}
	}
	if !createBrowserSession(w, repo, user.ID, secureCookies) {
		w.WriteHeader(http.StatusInternalServerError)
		_ = webui.LoginPage("Could not create session.", url.QueryEscape(next), sso).Render(r.Context(), w)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func newLogoutHandler(repo authRepository, secureCookies bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if cookie, err := r.Cookie(sessionCookieName); err == nil {
			_ = repo.DeleteSession(auth.HashSessionToken(cookie.Value))
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureCookies, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
}

func createBrowserSession(w http.ResponseWriter, repo authRepository, userID int64, secureCookies bool) bool {
	token, err := auth.NewSessionToken()
	if err != nil {
		return false
	}
	expiresAt := time.Now().UTC().Add(30 * 24 * time.Hour)
	if err := repo.CreateSession(auth.HashSessionToken(token), userID, expiresAt); err != nil {
		return false
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: token, Path: "/", Expires: expiresAt, HttpOnly: true, Secure: secureCookies, SameSite: http.SameSiteLaxMode})
	return true
}

func loadCurrentUser(r *http.Request, repo authRepository) (auth.CurrentUser, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return auth.CurrentUser{}, false
	}
	user, err := repo.LoadSession(auth.HashSessionToken(cookie.Value), time.Now().UTC())
	if err != nil {
		return auth.CurrentUser{}, false
	}
	return user, true
}

func requireAdminAPI(repo authRepository, authorize func(auth.CurrentUser, *http.Request) (bool, error), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := loadCurrentUser(r, repo)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		allowed := user.IsAdmin
		if !allowed && authorize != nil {
			var err error
			allowed, err = authorize(user, r)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
				return
			}
		}
		if !allowed {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithCurrentUser(r.Context(), user)))
	})
}

func requireSignedIn(repo authRepository, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := loadCurrentUser(r, repo)
		if !ok {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithCurrentUser(r.Context(), user)))
	})
}

func protectWorkspace(repo authRepository, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := loadCurrentUser(r, repo)
		if !ok {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		if !user.IsAdmin {
			allowed, err := repo.UserCanAccessPage(user.ID, pageSlugFromWorkspacePath(r.URL.Path))
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if !allowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(auth.WithCurrentUser(r.Context(), user)))
	})
}

func authorizePageRoute(repo authRepository) func(auth.CurrentUser, *http.Request) (bool, error) {
	return func(user auth.CurrentUser, r *http.Request) (bool, error) {
		pageSlug, _, ok := adminPageEventPath(r.URL.Path)
		if !ok {
			pageSlug, ok = adminPageBookingsPath(r.URL.Path)
		}
		if !ok {
			pageSlug, _, ok = adminPageCancelBookingPath(r.URL.Path)
		}
		if !ok {
			return false, nil
		}
		return repo.UserCanAccessPage(user.ID, pageSlug)
	}
}

func authorizeDefaultPage(repo authRepository) func(auth.CurrentUser, *http.Request) (bool, error) {
	return func(user auth.CurrentUser, r *http.Request) (bool, error) {
		return repo.UserCanAccessPage(user.ID, "default")
	}
}

func pageSlugFromWorkspacePath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 3 && parts[0] == "app" && parts[1] == "pages" {
		return parts[2]
	}
	return ""
}

func defaultWorkspacePath(repo authRepository, user auth.CurrentUser) (string, error) {
	pageSlug := "default"
	if !user.IsAdmin {
		var err error
		pageSlug, err = repo.FirstAccessiblePageSlug(user.ID)
		if err != nil {
			return "", err
		}
		if pageSlug == "" {
			return "/login?workspace=missing", nil
		}
	}
	return "/app/pages/" + url.PathEscape(pageSlug) + "/workspace", nil
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) || strings.Contains(strings.ToLower(next), "%5c") {
		return ""
	}
	return next
}
