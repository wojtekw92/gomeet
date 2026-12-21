package httpapi

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"gomeet/internal/auth"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpAdminRepository interface {
	ListUsers() ([]auth.ManagedUser, error)
	ListPagesWithMembers() ([]auth.ManagedPage, error)
	SavePage(string, string) error
	AddPageMember(string, string, string) error
	RemovePageMember(string, string) error
	emailDeliveryCountRepository
	calendarSyncFailureCountRepository
	pendingPaidHoldCountRepository
}

type adminTools struct{ repo mcpAdminRepository }

func (s schedulingTools) addAdminTools(server *mcp.Server, write bool) {
	repo, ok := s.repo.(mcpAdminRepository)
	if !ok {
		return
	}
	a := adminTools{repo}
	read := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "admin_list_users", Description: "List active GoMeet users and global administrator status across the instance.", Annotations: read}, a.users)
	mcp.AddTool(server, &mcp.Tool{Name: "admin_list_workspaces", Description: "List all workspaces, member IDs and workspace roles.", Annotations: read}, a.workspaces)
	mcp.AddTool(server, &mcp.Tool{Name: "admin_system_status", Description: "Check database readiness, email delivery counts, calendar failures and pending payment holds.", Annotations: read}, a.status)
	mcp.AddTool(server, &mcp.Tool{Name: "admin_list_event_types", Description: "List all hosts' event types in the configured workspace.", Annotations: read}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, eventList, error) {
		return s.listEvents(ctx, true)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "admin_list_bookings", Description: "List all hosts' bookings on the configured workspace. RFC3339 interval, maximum 31 days.", Annotations: read}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookingWindow) (*mcp.CallToolResult, bookingList, error) {
		return s.listBookings(ctx, in, true)
	})
	if write {
		mcp.AddTool(server, &mcp.Tool{Name: "admin_create_event_type", Description: "Publish a new free event for a host in the configured workspace. Slots use the meeting duration. Does not replace existing events."}, s.createEvent)
		mcp.AddTool(server, &mcp.Tool{Name: "admin_save_workspace", Description: "Create a workspace or change its display name by slug."}, a.saveWorkspace)
		mcp.AddTool(server, &mcp.Tool{Name: "admin_set_member", Description: "Grant workspace access or update an existing member's role label. All roles grant workspace access."}, a.setMember)
		mcp.AddTool(server, &mcp.Tool{Name: "admin_remove_member", Description: "Remove workspace membership. Global administrators retain access."}, a.removeMember)
	}
}

type createEventInput struct {
	HostEmail    string             `json:"host_email"`
	Slug         string             `json:"slug"`
	Name         string             `json:"name"`
	Timezone     string             `json:"timezone" jsonschema:"IANA time zone name"`
	Duration     int                `json:"duration_minutes"`
	Description  string             `json:"description,omitempty"`
	Availability []availabilityRule `json:"availability" jsonschema:"Weekly ranges using weekday names and HH:MM start and end times"`
}

func (s schedulingTools) createEvent(_ context.Context, _ *mcp.CallToolRequest, in createEventInput) (*mcp.CallToolResult, eventSummary, error) {
	if !validMCPSlug(in.Slug) || in.Duration < 1 || in.Duration > 1440 || len(in.Availability) == 0 {
		return nil, eventSummary{}, errors.New("provide a valid slug, duration in minutes and weekly availability")
	}
	host, err := s.repo.LoadLoginUserByEmail(in.HostEmail)
	if err != nil {
		return nil, eventSummary{}, errors.New("unknown host")
	}
	allowed, err := s.repo.UserCanAccessPage(host.ID, s.page)
	if err != nil || !allowed && !host.IsAdmin {
		return nil, eventSummary{}, errors.New("host needs workspace access first")
	}
	input := adminEventConfig{PageSlug: s.page, HostUserUID: host.UID, Slug: in.Slug, Name: in.Name, Description: in.Description, Timezone: in.Timezone, DurationMinutes: in.Duration, SlotIntervalMinutes: in.Duration, MaxFutureMinutes: 30 * 24 * 60, Availability: in.Availability}
	e, err := input.toBookingEventConfig()
	if err != nil {
		return nil, eventSummary{}, errors.New("invalid availability")
	}
	if err := s.repo.CreateEventConfig(e); err != nil {
		return nil, eventSummary{}, errors.New("cannot create event; check slug, time zone and availability")
	}
	return nil, s.summarizeEvent(e), nil
}

type adminUser struct {
	UID   string `json:"user_uid"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Admin bool   `json:"is_admin"`
	Login bool   `json:"login_enabled"`
}
type userList struct {
	Users []adminUser `json:"users"`
}

func (a adminTools) users(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, userList, error) {
	users, err := a.repo.ListUsers()
	if err != nil {
		return nil, userList{}, errors.New("cannot load users")
	}
	result := userList{Users: []adminUser{}}
	for _, u := range users {
		if u.UID == "system" {
			continue
		}
		result.Users = append(result.Users, adminUser{u.UID, u.Name, u.Email, u.IsAdmin, u.HasPassword})
	}
	return nil, result, nil
}

type memberSummary struct {
	UID  string `json:"user_uid"`
	Role string `json:"role"`
}
type workspaceSummary struct {
	Slug    string          `json:"page_slug"`
	Name    string          `json:"name"`
	Members []memberSummary `json:"members"`
}
type workspaceList struct {
	Workspaces []workspaceSummary `json:"workspaces"`
}

func (a adminTools) workspaces(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, workspaceList, error) {
	pages, err := a.repo.ListPagesWithMembers()
	if err != nil {
		return nil, workspaceList{}, errors.New("cannot load workspaces")
	}
	result := workspaceList{Workspaces: []workspaceSummary{}}
	for _, page := range pages {
		item := workspaceSummary{page.Slug, page.Name, []memberSummary{}}
		for _, m := range page.Members {
			if m.UserUID != "system" {
				item.Members = append(item.Members, memberSummary{m.UserUID, m.Role})
			}
		}
		result.Workspaces = append(result.Workspaces, item)
	}
	return nil, result, nil
}

type systemSummary struct {
	Ready            bool           `json:"ready"`
	Email            map[string]int `json:"email_deliveries"`
	CalendarFailures int            `json:"calendar_failures"`
	PendingHolds     int            `json:"pending_holds"`
}

func (a adminTools) status(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, systemSummary, error) {
	var status systemSummary
	status.Ready = repositoryReady(a.repo)
	counts, err := a.repo.CountEmailDeliveriesByStatus()
	if err != nil {
		return nil, status, errors.New("cannot load email status")
	}
	status.Email = counts
	status.CalendarFailures, err = a.repo.CountCalendarSyncFailures()
	if err != nil {
		return nil, status, errors.New("cannot load calendar status")
	}
	status.PendingHolds, err = a.repo.CountPendingPaidHolds(time.Now())
	if err != nil {
		return nil, status, errors.New("cannot load payment status")
	}
	return nil, status, nil
}

type adminResult struct {
	OK bool `json:"ok"`
}
type workspaceInput struct {
	Slug string `json:"page_slug"`
	Name string `json:"name"`
}

func validMCPSlug(slug string) bool {
	valid, _ := regexp.MatchString(`^[a-z0-9][a-z0-9_-]{0,62}$`, slug)
	return valid
}

func (a adminTools) saveWorkspace(_ context.Context, _ *mcp.CallToolRequest, in workspaceInput) (*mcp.CallToolResult, adminResult, error) {
	if !validMCPSlug(in.Slug) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 {
		return nil, adminResult{}, errors.New("provide a short lowercase workspace slug and display name")
	}
	if err := a.repo.SavePage(in.Slug, in.Name); err != nil {
		return nil, adminResult{}, errors.New("cannot save workspace")
	}
	return nil, adminResult{true}, nil
}

type memberInput struct {
	Page string `json:"page_slug"`
	UID  string `json:"user_uid"`
}
type setMemberInput struct {
	memberInput
	Role string `json:"role" jsonschema:"member, admin or owner"`
}

func (a adminTools) setMember(_ context.Context, _ *mcp.CallToolRequest, in setMemberInput) (*mcp.CallToolResult, adminResult, error) {
	if !validAdminPageRole(in.Role) || strings.EqualFold(strings.TrimSpace(in.UID), "system") {
		return nil, adminResult{}, errors.New("invalid member or role")
	}
	if err := a.repo.AddPageMember(in.Page, in.UID, in.Role); err != nil {
		return nil, adminResult{}, errors.New("cannot set member; check workspace and user IDs")
	}
	return nil, adminResult{true}, nil
}

func (a adminTools) removeMember(_ context.Context, _ *mcp.CallToolRequest, in memberInput) (*mcp.CallToolResult, adminResult, error) {
	if strings.EqualFold(strings.TrimSpace(in.UID), "system") {
		return nil, adminResult{}, errors.New("invalid member")
	}
	if err := a.repo.RemovePageMember(in.Page, in.UID); err != nil {
		return nil, adminResult{}, errors.New("cannot remove member; check workspace and user IDs")
	}
	return nil, adminResult{true}, nil
}
