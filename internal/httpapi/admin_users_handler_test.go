package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gomeet/internal/auth"
)

func TestAdminUsersHandlerRejectsInvalidAction(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"bad_action"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "Choose a valid admin action.") {
		t.Fatalf("body missing friendly error: %s", response.Body.String())
	}
}

func TestAdminUsersHandlerRejectsInvalidRole(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"add_member"}, "page_slug": {"sales"}, "user_uid": {"ada@example.com"}, "role": {"viewer"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "role must be owner, admin, or member") {
		t.Fatalf("body missing role error: %s", response.Body.String())
	}
	if repo.addMemberCalled {
		t.Fatalf("AddPageMember called for invalid role")
	}
}

func TestAdminUsersHandlerCreatesAdminUser(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"create_user"}, "email": {"admin@example.com"}, "name": {"Admin"}, "password": {"change-me"}, "is_admin": {"1"}})

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusSeeOther, response.Body.String())
	}
	if repo.createdEmail != "admin@example.com" || !repo.createdAdmin {
		t.Fatalf("created user = %q admin %v, want admin@example.com admin true", repo.createdEmail, repo.createdAdmin)
	}
	if location := response.Header().Get("Location"); location != "/admin/users?updated=user_created" {
		t.Fatalf("redirect location = %q, want user-created feedback", location)
	}
}

func TestAdminUsersHandlerShowsDuplicateEmailError(t *testing.T) {
	repo := &adminUsersHandlerRepo{createErr: errors.New("a user with this email already exists")}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"create_user"}, "email": {"admin@example.com"}, "name": {"Admin"}, "password": {"change-me"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "a user with this email already exists") {
		t.Fatalf("body missing duplicate error: %s", response.Body.String())
	}
	for _, want := range []string{"value=\"Admin\"", "value=\"admin@example.com\"", "open"} {
		if !strings.Contains(response.Body.String(), want) {
			t.Fatalf("body missing retained form value %q: %s", want, response.Body.String())
		}
	}
}

func TestAdminUsersHandlerRejectsShortPassword(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"create_user"}, "email": {"admin@example.com"}, "name": {"Admin"}, "password": {"short"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "Password must be at least 8 characters.") {
		t.Fatalf("body missing password length error: %s", response.Body.String())
	}
	if repo.createdEmail != "" {
		t.Fatalf("CreateLoginUser called for short password")
	}
}

func TestAdminUsersHandlerUpdatesGlobalAccess(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"set_global_access"}, "user_uid": {"member@example.com"}, "is_admin": {"1"}})

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusSeeOther, response.Body.String())
	}
	if repo.globalAccessUID != "member@example.com" || !repo.globalAccessAdmin {
		t.Fatalf("global access update = %q/%v, want member@example.com/true", repo.globalAccessUID, repo.globalAccessAdmin)
	}
}

func TestAdminUsersHandlerRejectsChangingOwnGlobalAccess(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"set_global_access"}, "user_uid": {"admin@example.com"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "You cannot change your own global access") {
		t.Fatalf("body missing self-access error: %s", response.Body.String())
	}
	if repo.globalAccessUID != "" {
		t.Fatalf("SetUserAdmin called for current user")
	}
}

func TestAdminUsersHandlerRemovesUser(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"remove_user"}, "user_uid": {"member@example.com"}})

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusSeeOther, response.Body.String())
	}
	if repo.removedUserUID != "member@example.com" {
		t.Fatalf("removed user = %q, want member@example.com", repo.removedUserUID)
	}
}

func TestAdminUsersHandlerRejectsRemovingCurrentUser(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"remove_user"}, "user_uid": {"admin@example.com"}})

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	if !strings.Contains(response.Body.String(), "You cannot remove your own user") {
		t.Fatalf("body missing self-removal error: %s", response.Body.String())
	}
	if repo.removedUserUID != "" {
		t.Fatalf("DeactivateLoginUser called for current user")
	}
}

func TestAdminUsersHandlerEnablesLoginForWorkspaceIdentity(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"enable_login"}, "user_uid": {"alice"}, "password": {"change-me"}})

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusSeeOther, response.Body.String())
	}
	if repo.enabledLoginUID != "alice" || repo.enabledPasswordHash == "" {
		t.Fatalf("enabled login = %q/%q, want alice/non-empty hash", repo.enabledLoginUID, repo.enabledPasswordHash)
	}
}

func TestAdminUsersHandlerResetsAnotherUsersPassword(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"reset_password"}, "user_uid": {"alice"}, "password": {"new-password"}})

	if response.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusSeeOther, response.Body.String())
	}
	if repo.resetPasswordEmail != "alice@example.com" || repo.resetPasswordHash == "" {
		t.Fatalf("reset password = %q/%q, want alice@example.com/non-empty hash", repo.resetPasswordEmail, repo.resetPasswordHash)
	}
}

func TestAdminUsersHandlerRejectsShortResetPassword(t *testing.T) {
	repo := &adminUsersHandlerRepo{}
	response := postAdminUsersHandlerForm(repo, url.Values{"action": {"reset_password"}, "user_uid": {"alice"}, "password": {"short"}})

	if response.Code != http.StatusBadRequest || repo.resetPasswordEmail != "" {
		t.Fatalf("status = %d reset = %q, want 400 and no reset", response.Code, repo.resetPasswordEmail)
	}
}

func postAdminUsersHandlerForm(repo *adminUsersHandlerRepo, form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/admin/users", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request = request.WithContext(auth.WithCurrentUser(request.Context(), auth.CurrentUser{UID: "admin@example.com", Email: "admin@example.com", IsAdmin: true}))
	response := httptest.NewRecorder()
	NewAdminUsersHandler(repo).ServeHTTP(response, request)
	return response
}

type adminUsersHandlerRepo struct {
	createErr           error
	createdEmail        string
	createdAdmin        bool
	addMemberCalled     bool
	globalAccessUID     string
	globalAccessAdmin   bool
	removedUserUID      string
	enabledLoginUID     string
	enabledPasswordHash string
	resetPasswordEmail  string
	resetPasswordHash   string
}

func (r *adminUsersHandlerRepo) ListUsers() ([]auth.ManagedUser, error) {
	return nil, nil
}

func (r *adminUsersHandlerRepo) CreateLoginUser(email, name, passwordHash string, isAdmin bool) (auth.ManagedUser, error) {
	r.createdEmail = email
	r.createdAdmin = isAdmin
	if r.createErr != nil {
		return auth.ManagedUser{}, r.createErr
	}
	return auth.ManagedUser{UID: email, Email: email, Name: name, IsAdmin: isAdmin, HasPassword: true}, nil
}

func (r *adminUsersHandlerRepo) ListPagesWithMembers() ([]auth.ManagedPage, error) {
	return nil, nil
}

func (r *adminUsersHandlerRepo) SavePage(slug, name string) error {
	return nil
}

func (r *adminUsersHandlerRepo) AddPageMember(pageSlug, userUID, role string) error {
	r.addMemberCalled = true
	return nil
}

func (r *adminUsersHandlerRepo) RemovePageMember(pageSlug, userUID string) error {
	return nil
}

func (r *adminUsersHandlerRepo) SetUserAdmin(userUID string, isAdmin bool) error {
	r.globalAccessUID = userUID
	r.globalAccessAdmin = isAdmin
	return nil
}

func (r *adminUsersHandlerRepo) DeactivateLoginUser(userUID string) error {
	r.removedUserUID = userUID
	return nil
}

func (r *adminUsersHandlerRepo) LoadUserEmailByUID(uid string) (string, error) {
	return uid + "@example.com", nil
}

func (r *adminUsersHandlerRepo) ResetPassword(email, passwordHash string) error {
	r.resetPasswordEmail = email
	r.resetPasswordHash = passwordHash
	return nil
}

func (r *adminUsersHandlerRepo) EnableLoginUser(userUID, passwordHash string) error {
	r.enabledLoginUID = userUID
	r.enabledPasswordHash = passwordHash
	return nil
}
