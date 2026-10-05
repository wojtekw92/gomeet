package webui

import (
	"context"
	"net/url"

	"gomeet/internal/auth"
)

// AppNav is the data behind AppHeader, the shared signed-in navigation bar.
type AppNav struct {
	WorkspaceURL string
	UsersURL     string
	StatusURL    string
	Active       string
	IsAdmin      bool
}

func NewAppNav(pageSlug, active string, isAdmin bool) AppNav {
	if pageSlug == "" {
		pageSlug = "default"
	}
	return AppNav{
		WorkspaceURL: "/app/pages/" + url.PathEscape(pageSlug) + "/workspace",
		UsersURL:     "/admin/users?workspace=" + url.QueryEscape(pageSlug),
		StatusURL:    "/admin/status?workspace=" + url.QueryEscape(pageSlug),
		Active:       active,
		IsAdmin:      isAdmin,
	}
}

func appNavForRequest(ctx context.Context, pageSlug string) AppNav {
	user, _ := auth.CurrentUserFromContext(ctx)
	return NewAppNav(pageSlug, "workspace", user.IsAdmin)
}
