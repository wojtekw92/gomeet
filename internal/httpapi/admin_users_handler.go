package httpapi

import (
	"net/http"
	"strings"

	"gomeet/internal/auth"
	"gomeet/internal/webui"
)

type adminUsersRepository interface {
	ListUsers() ([]auth.ManagedUser, error)
	CreateLoginUser(email, name, passwordHash string, isAdmin bool) (auth.ManagedUser, error)
	ListPagesWithMembers() ([]auth.ManagedPage, error)
	SavePage(slug, name string) error
	AddPageMember(pageSlug, userUID, role string) error
	RemovePageMember(pageSlug, userUID string) error
}

func NewAdminUsersHandler(repo adminUsersRepository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			renderAdminUsers(w, r, repo, "", "")
		case http.MethodPost:
			handleAdminUsersPost(w, r, repo)
		default:
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func handleAdminUsersPost(w http.ResponseWriter, r *http.Request, repo adminUsersRepository) {
	if err := r.ParseForm(); err != nil {
		renderAdminUsers(w, r, repo, "", "Invalid form submission.")
		return
	}

	var err error
	switch r.FormValue("action") {
	case "create_user":
		password := r.FormValue("password")
		if strings.TrimSpace(password) == "" {
			err = errText("password is required")
			break
		}
		if len(password) < minPasswordLength {
			err = errText("Password must be at least 8 characters.")
			break
		}
		var hash string
		hash, err = auth.HashPassword(password)
		if err == nil {
			_, err = repo.CreateLoginUser(r.FormValue("email"), r.FormValue("name"), hash, r.FormValue("is_admin") != "")
		}
	case "save_page":
		err = repo.SavePage(r.FormValue("page_slug"), r.FormValue("page_name"))
	case "add_member":
		if !validAdminPageRole(r.FormValue("role")) {
			err = errText("role must be owner, admin, or member")
			break
		}
		err = repo.AddPageMember(r.FormValue("page_slug"), r.FormValue("user_uid"), r.FormValue("role"))
	case "remove_member":
		err = repo.RemovePageMember(r.FormValue("page_slug"), r.FormValue("user_uid"))
	default:
		err = errText("Choose a valid admin action.")
	}
	if err != nil {
		renderAdminUsers(w, r, repo, "", err.Error())
		return
	}

	http.Redirect(w, r, "/admin/users?updated=1", http.StatusSeeOther)
}

func renderAdminUsers(w http.ResponseWriter, r *http.Request, repo adminUsersRepository, message, errorText string) {
	users, err := repo.ListUsers()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	pages, err := repo.ListPagesWithMembers()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if message == "" && r.URL.Query().Get("updated") == "1" {
		message = "Admin settings saved."
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if errorText != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = webui.AdminUsersPageView(webui.AdminUsersPage{Users: users, Pages: pages, Message: message, Error: errorText}).Render(r.Context(), w)
}

type errText string

func (e errText) Error() string { return string(e) }

func validAdminPageRole(role string) bool {
	switch strings.TrimSpace(role) {
	case "owner", "admin", "member":
		return true
	default:
		return false
	}
}
