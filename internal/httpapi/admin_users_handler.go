package httpapi

import (
	"net/http"
	"net/url"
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
	SetUserAdmin(userUID string, isAdmin bool) error
	DeactivateLoginUser(userUID string) error
	EnableLoginUser(userUID, passwordHash string) error
	LoadUserEmailByUID(uid string) (string, error)
	ResetPassword(email, passwordHash string) error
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
	updated := "settings_saved"
	switch r.FormValue("action") {
	case "create_user":
		updated = "user_created"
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
		updated = "workspace_saved"
		err = repo.SavePage(r.FormValue("page_slug"), r.FormValue("page_name"))
	case "add_member":
		updated = "member_saved"
		if !validAdminPageRole(r.FormValue("role")) {
			err = errText("role must be owner, admin, or member")
			break
		}
		err = repo.AddPageMember(r.FormValue("page_slug"), r.FormValue("user_uid"), r.FormValue("role"))
	case "remove_member":
		updated = "member_removed"
		err = repo.RemovePageMember(r.FormValue("page_slug"), r.FormValue("user_uid"))
	case "set_global_access":
		updated = "global_access_saved"
		userUID := strings.TrimSpace(r.FormValue("user_uid"))
		if currentUser, ok := auth.CurrentUserFromContext(r.Context()); ok && strings.EqualFold(currentUser.UID, userUID) {
			err = errText("You cannot change your own global access.")
			break
		}
		err = repo.SetUserAdmin(userUID, r.FormValue("is_admin") == "1")
	case "remove_user":
		updated = "user_removed"
		userUID := strings.TrimSpace(r.FormValue("user_uid"))
		if currentUser, ok := auth.CurrentUserFromContext(r.Context()); ok && strings.EqualFold(currentUser.UID, userUID) {
			err = errText("You cannot remove your own user.")
			break
		}
		err = repo.DeactivateLoginUser(userUID)
	case "enable_login":
		updated = "login_enabled"
		password := r.FormValue("password")
		if len(password) < minPasswordLength {
			err = errText("Password must be at least 8 characters.")
			break
		}
		var hash string
		hash, err = auth.HashPassword(password)
		if err == nil {
			err = repo.EnableLoginUser(r.FormValue("user_uid"), hash)
		}
	case "reset_password":
		updated = "password_reset"
		password := r.FormValue("password")
		if len(password) < minPasswordLength {
			err = errText("Password must be at least 8 characters.")
			break
		}
		var email, hash string
		email, err = repo.LoadUserEmailByUID(r.FormValue("user_uid"))
		if err == nil {
			hash, err = auth.HashPassword(password)
		}
		if err == nil {
			err = repo.ResetPassword(email, hash)
		}
	default:
		err = errText("Choose a valid admin action.")
	}
	if err != nil {
		renderAdminUsers(w, r, repo, "", err.Error())
		return
	}

	values := url.Values{"updated": {updated}}
	if workspace := strings.TrimSpace(r.URL.Query().Get("workspace")); workspace != "" {
		values.Set("workspace", workspace)
	}
	http.Redirect(w, r, "/admin/users?"+values.Encode(), http.StatusSeeOther)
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
	if message == "" {
		message = adminUsersSuccessMessage(r.URL.Query().Get("updated"))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if errorText != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	page := webui.NewAdminUsersPage(users, pages, adminUsersForm(r), message, errorText)
	workspaceSlug := adminUsersWorkspaceSlug(pages, r.URL.Query().Get("workspace"))
	page.WorkspaceURL = "/app/pages/" + url.PathEscape(workspaceSlug) + "/workspace"
	page.StatusURL = "/admin/status?workspace=" + url.QueryEscape(workspaceSlug)
	page.UsersURL = "/admin/users?workspace=" + url.QueryEscape(workspaceSlug)
	page.ActionURL = "/admin/users?workspace=" + url.QueryEscape(workspaceSlug)
	if currentUser, ok := auth.CurrentUserFromContext(r.Context()); ok {
		page.CurrentUserUID = currentUser.UID
	}
	_ = webui.AdminUsersPageView(page).Render(r.Context(), w)
}

func adminUsersWorkspaceSlug(pages []auth.ManagedPage, requested string) string {
	requested = strings.TrimSpace(requested)
	for _, page := range pages {
		if page.Slug == requested {
			return page.Slug
		}
	}
	return "default"
}

func adminUsersForm(r *http.Request) webui.AdminUsersForm {
	role := strings.TrimSpace(r.FormValue("role"))
	if role == "" {
		role = "member"
	}
	return webui.AdminUsersForm{
		Action:     strings.TrimSpace(r.FormValue("action")),
		Context:    strings.TrimSpace(r.FormValue("context")),
		Email:      strings.TrimSpace(r.FormValue("email")),
		Name:       strings.TrimSpace(r.FormValue("name")),
		IsAdmin:    r.FormValue("is_admin") != "",
		PageSlug:   strings.TrimSpace(r.FormValue("page_slug")),
		PageName:   strings.TrimSpace(r.FormValue("page_name")),
		UserUID:    strings.TrimSpace(r.FormValue("user_uid")),
		MemberRole: role,
	}
}

func adminUsersSuccessMessage(updated string) string {
	switch updated {
	case "user_created":
		return "User created. Assign workspace access below when needed."
	case "workspace_saved":
		return "Workspace saved."
	case "member_saved":
		return "Workspace access saved."
	case "member_removed":
		return "Workspace access removed."
	case "global_access_saved":
		return "Global access updated."
	case "user_removed":
		return "User removed. Their booking history is preserved."
	case "password_reset":
		return "Password updated. The user was signed out everywhere and must use the new password."
	case "login_enabled":
		return "Login enabled. The user can now sign in with their email and temporary password."
	case "settings_saved", "1":
		return "Admin settings saved."
	default:
		return ""
	}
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
