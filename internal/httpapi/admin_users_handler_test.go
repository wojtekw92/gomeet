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

func postAdminUsersHandlerForm(repo *adminUsersHandlerRepo, form url.Values) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/admin/users", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	NewAdminUsersHandler(repo).ServeHTTP(response, request)
	return response
}

type adminUsersHandlerRepo struct {
	createErr       error
	createdEmail    string
	createdAdmin    bool
	addMemberCalled bool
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
