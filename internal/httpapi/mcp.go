package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/email"
	"gomeet/internal/links"
	"gomeet/internal/payment"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type MCPConfig struct {
	Enabled   bool
	Token     string
	HostEmail string
	Page      string
	Write     bool
	OAuth     bool
	Admin     bool
}

func (c MCPConfig) Validate(oidcEnabled bool) error {
	if !c.Enabled {
		return nil
	}
	if strings.TrimSpace(c.Page) == "" {
		return errors.New("GOMEET_MCP_PAGE is required for MCP")
	}
	if c.OAuth {
		if !oidcEnabled {
			return errors.New("GOMEET_MCP_OAUTH requires GOMEET_OIDC_ENABLED")
		}
		if c.Token != "" || c.HostEmail != "" {
			return errors.New("clear GOMEET_MCP_TOKEN and GOMEET_MCP_HOST_EMAIL for OAuth")
		}
		return nil
	}
	if c.Admin {
		return errors.New("GOMEET_MCP_ADMIN requires GOMEET_MCP_OAUTH")
	}
	if len(c.Token) < 32 || strings.ContainsAny(c.Token, " \t\r\n") {
		return errors.New("GOMEET_MCP_TOKEN must contain at least 32 characters without whitespace")
	}
	if strings.TrimSpace(c.HostEmail) == "" {
		return errors.New("GOMEET_MCP_HOST_EMAIL is required for MCP")
	}
	return nil
}

type schedulingTools struct {
	repo            routerRepository
	notifier        *email.Notifier
	page, publicURL string
}

func (tools schedulingTools) server(version string, write, admin bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "gomeet", Version: version}, nil)
	read := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(server, &mcp.Tool{Name: "list_event_types", Description: "List this host's event types and public booking links.", Annotations: read}, tools.events)
	mcp.AddTool(server, &mcp.Tool{Name: "get_availability", Description: "List bookable slots on one date in the event time zone.", Annotations: read}, tools.availability)
	mcp.AddTool(server, &mcp.Tool{Name: "list_bookings", Description: "List bookings overlapping an RFC3339 time window of up to 31 days, including cancelled bookings.", Annotations: read}, tools.bookings)
	if write {
		mcp.AddTool(server, &mcp.Tool{Name: "create_booking", Description: "Book an available slot and notify participants. Paid events create a pending manual payment hold."}, tools.create)
		mcp.AddTool(server, &mcp.Tool{Name: "reschedule_booking", Description: "Move a booking to another available slot of the same event and notify participants."}, tools.reschedule)
		mcp.AddTool(server, &mcp.Tool{Name: "cancel_booking", Description: "Cancel a booking and notify participants. This cannot be undone."}, tools.cancel)
	}
	if admin {
		tools.addAdminTools(server, write)
	}
	return server
}

func newMCPHandler(repo routerRepository, notifier *email.Notifier, config RouterConfig) http.Handler {
	c := config.MCP
	tools := schedulingTools{repo, notifier, c.Page, config.PublicURL}
	// Separate registries ensure a tool omitted from discovery cannot be invoked by name.
	type permissions struct{ write, admin bool }
	servers := make(map[permissions]*mcp.Server)
	for _, access := range []permissions{{}, {write: true}, {admin: true}, {true, true}} {
		if access.write && !c.Write || access.admin && !c.Admin {
			continue
		}
		servers[access] = tools.server(config.Version, access.write, access.admin)
	}
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		access := permissions{write: c.Write}
		if c.OAuth {
			info := mcpauth.TokenInfoFromContext(r.Context())
			user, _ := auth.CurrentUserFromContext(r.Context())
			access.write = c.Write && slices.Contains(info.Scopes, writeScope)
			access.admin = c.Admin && user.IsAdmin && slices.Contains(info.Scopes, adminScope)
		}
		return servers[access]
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxRequestBodyBytes})
	var authenticated http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var user auth.CurrentUser
		var err error
		if c.OAuth {
			p := config.Identity
			user, err = p.repo.LoadOIDCUser(p.config.Issuer, mcpauth.TokenInfoFromContext(r.Context()).UserID)
		} else {
			scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
			if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(token), []byte(c.Token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="gomeet"`)
				http.Error(w, "invalid bearer token", http.StatusUnauthorized)
				return
			}
			user, err = repo.LoadLoginUserByEmail(c.HostEmail)
		}
		if err != nil || user.UID == "" {
			http.Error(w, "host unavailable", http.StatusForbidden)
			return
		}
		if !user.IsAdmin {
			ok, err := repo.UserCanAccessPage(user.ID, c.Page)
			if err != nil || !ok {
				http.Error(w, "workspace unavailable", http.StatusForbidden)
				return
			}
		}
		transport.ServeHTTP(w, r.WithContext(auth.WithCurrentUser(r.Context(), user)))
	})
	if c.OAuth {
		p := config.Identity
		authenticated = mcpauth.RequireBearerToken(p.verifyAccessToken, &mcpauth.RequireBearerTokenOptions{Scopes: []string{readScope}, ResourceMetadataURL: p.publicURL + metadataPath})(authenticated)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setNoStore(w)
		if origin := r.Header.Get("Origin"); origin != "" && origin != strings.TrimSuffix(config.PublicURL, "/") {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		authenticated.ServeHTTP(w, r)
	})
}

func (s schedulingTools) owns(ctx context.Context, page, host string) bool {
	user, ok := auth.CurrentUserFromContext(ctx)
	return ok && user.UID == host && page == s.page
}

func (s schedulingTools) event(ctx context.Context, slug string) (booking.EventConfig, error) {
	e, err := s.repo.LoadEventConfigByPageSlug(s.page, slug)
	if err != nil || !s.owns(ctx, e.PageSlug, e.HostUserUID) {
		return booking.EventConfig{}, errors.New("event not found")
	}
	return e, nil
}

type eventSummary struct {
	HostUID         string `json:"host_user_uid"`
	Slug            string `json:"event_slug"`
	Name            string `json:"name"`
	Timezone        string `json:"timezone"`
	DurationMinutes int    `json:"duration_minutes"`
	Paid            bool   `json:"paid"`
	URL             string `json:"url"`
}
type eventList struct {
	Events []eventSummary `json:"events"`
}

func (s schedulingTools) events(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, eventList, error) {
	return s.listEvents(ctx, false)
}

func (s schedulingTools) summarizeEvent(e booking.EventConfig) eventSummary {
	path := "/pages/" + url.PathEscape(s.page) + "/events/" + url.PathEscape(e.Slug)
	return eventSummary{HostUID: e.HostUserUID, Slug: e.Slug, Name: e.Name, Timezone: e.Timezone, DurationMinutes: int(e.Duration / time.Minute), Paid: e.Paid, URL: links.Join(s.publicURL, path)}
}

func (s schedulingTools) listEvents(ctx context.Context, workspace bool) (*mcp.CallToolResult, eventList, error) {
	configs, err := s.repo.ListEventConfigsByPageSlug(s.page)
	if err != nil {
		return nil, eventList{}, errors.New("cannot load events")
	}
	out := eventList{Events: []eventSummary{}}
	for _, e := range configs {
		if workspace && e.PageSlug == s.page || s.owns(ctx, e.PageSlug, e.HostUserUID) {
			out.Events = append(out.Events, s.summarizeEvent(e))
		}
	}
	return nil, out, nil
}

type availabilityInput struct {
	EventSlug string `json:"event_slug"`
	Date      string `json:"date" jsonschema:"YYYY-MM-DD in the event time zone"`
}

func (s schedulingTools) availability(ctx context.Context, _ *mcp.CallToolRequest, in availabilityInput) (*mcp.CallToolResult, slotResponse, error) {
	e, err := s.event(ctx, in.EventSlug)
	if err != nil {
		return nil, slotResponse{}, err
	}
	loc, err := time.LoadLocation(e.Timezone)
	if err != nil {
		return nil, slotResponse{}, errors.New("event time zone unavailable")
	}
	day, err := time.ParseInLocation(time.DateOnly, in.Date, loc)
	if err != nil {
		return nil, slotResponse{}, errors.New("date must be YYYY-MM-DD")
	}
	req, err := e.SlotRequest(day, time.Now())
	if err != nil {
		return nil, slotResponse{}, errors.New("invalid event configuration")
	}
	req.Busy, err = s.repo.BusyWindowsForHost(e.HostUserUID, day, day.AddDate(0, 0, 1))
	if err != nil {
		return nil, slotResponse{}, errors.New("cannot load busy times")
	}
	slots, err := booking.GenerateSlots(req)
	if err != nil {
		return nil, slotResponse{}, errors.New("cannot calculate slots")
	}
	return nil, newSlotResponse(slots), nil
}

type bookingWindow struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// Only return fields the integration needs. Manage and guest tokens stay private.
type bookingSummary struct {
	HostUID       string    `json:"host_user_uid"`
	UID           string    `json:"uid"`
	EventSlug     string    `json:"event_slug"`
	Status        string    `json:"status"`
	CustomerName  string    `json:"customer_name"`
	CustomerEmail string    `json:"customer_email"`
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"`
}
type bookingList struct {
	Bookings []bookingSummary `json:"bookings"`
}

func summarizeBooking(b booking.Booking) bookingSummary {
	return bookingSummary{HostUID: b.HostUserUID, UID: b.UID, EventSlug: b.EventSlug, Status: b.Status, CustomerName: b.CustomerName, CustomerEmail: b.CustomerEmail, Start: b.Start, End: b.End}
}

func (s schedulingTools) bookings(ctx context.Context, _ *mcp.CallToolRequest, in bookingWindow) (*mcp.CallToolResult, bookingList, error) {
	return s.listBookings(ctx, in, false)
}

func (s schedulingTools) listBookings(ctx context.Context, in bookingWindow, workspace bool) (*mcp.CallToolResult, bookingList, error) {
	if !in.End.After(in.Start) || in.End.Sub(in.Start) > 31*24*time.Hour {
		return nil, bookingList{}, errors.New("provide a positive time window of at most 31 days")
	}
	rows, err := s.repo.ListBookingsForPage(s.page, in.Start, in.End)
	if err != nil {
		return nil, bookingList{}, errors.New("cannot load bookings")
	}
	out := bookingList{Bookings: []bookingSummary{}}
	for _, b := range rows {
		if workspace && b.PageSlug == s.page || s.owns(ctx, b.PageSlug, b.HostUserUID) {
			out.Bookings = append(out.Bookings, summarizeBooking(b))
		}
	}
	return nil, out, nil
}

type createInput struct {
	EventSlug     string    `json:"event_slug"`
	StartAt       time.Time `json:"start_at" jsonschema:"RFC3339 start returned by get_availability"`
	CustomerName  string    `json:"customer_name"`
	CustomerEmail string    `json:"customer_email"`
	CustomerPhone string    `json:"customer_phone,omitempty"`
	CustomerNotes string    `json:"customer_notes,omitempty"`
}

func (s schedulingTools) create(ctx context.Context, _ *mcp.CallToolRequest, in createInput) (*mcp.CallToolResult, bookingSummary, error) {
	e, err := s.event(ctx, in.EventSlug)
	if err != nil {
		return nil, bookingSummary{}, err
	}
	if err := booking.ValidateBookingInput(in.CustomerName, in.CustomerEmail, in.CustomerPhone, in.CustomerNotes, nil); err != nil {
		return nil, bookingSummary{}, err
	}
	slots, err := e.SlotRequest(in.StartAt, time.Now())
	if err != nil {
		return nil, bookingSummary{}, errors.New("invalid event configuration")
	}
	var checkout payment.Checkout
	if e.Paid {
		checkout, err = payment.NewManualProvider().CreateCheckout()
		if err != nil {
			return nil, bookingSummary{}, errors.New("cannot create payment hold")
		}
	}
	b, err := booking.CreateBooking(booking.CreateBookingRequest{
		Slot: booking.BookingSlotRequest{Slots: slots, StartAt: in.StartAt}, Repository: s.repo,
		PageSlug: e.PageSlug, HostUserUID: e.HostUserUID, OrganizerEmail: e.OrganizerEmail, EventSlug: e.Slug,
		Paid: e.Paid, PaymentTTL: e.PaymentTTL, PaymentProviderID: checkout.ProviderID,
		CustomerName: in.CustomerName, CustomerEmail: in.CustomerEmail, CustomerPhone: in.CustomerPhone, CustomerNotes: in.CustomerNotes,
	})
	if err != nil {
		return nil, bookingSummary{}, errors.New("cannot create booking; check availability")
	}
	if s.notifier != nil {
		sendCreatedBookingNotification(ctx, s.repo, s.notifier, e, b, s.publicURL)
	}
	return nil, summarizeBooking(b), nil
}

func (s schedulingTools) loadBooking(ctx context.Context, uid string) (booking.Booking, error) {
	b, err := s.repo.LoadBookingByUID(uid)
	if err != nil || !s.owns(ctx, b.PageSlug, b.HostUserUID) {
		return booking.Booking{}, errors.New("booking not found")
	}
	return b, nil
}

type rescheduleInput struct {
	UID     string    `json:"uid"`
	StartAt time.Time `json:"start_at" jsonschema:"RFC3339 start returned by get_availability"`
}

func (s schedulingTools) reschedule(ctx context.Context, _ *mcp.CallToolRequest, in rescheduleInput) (*mcp.CallToolResult, bookingSummary, error) {
	b, err := s.loadBooking(ctx, in.UID)
	if err != nil {
		return nil, bookingSummary{}, err
	}
	e, err := s.event(ctx, b.EventSlug)
	if err != nil {
		return nil, bookingSummary{}, err
	}
	slots, err := e.SlotRequest(in.StartAt, time.Now())
	if err != nil {
		return nil, bookingSummary{}, errors.New("invalid event configuration")
	}
	moved, err := booking.RescheduleBooking(booking.RescheduleBookingRequest{Booking: b, Slot: booking.BookingSlotRequest{Slots: slots, StartAt: in.StartAt}, Repository: s.repo})
	if err != nil {
		return nil, bookingSummary{}, errors.New("cannot reschedule booking; check status and availability")
	}
	if s.notifier != nil {
		sendRescheduleNotification(ctx, s.repo, s.notifier, moved, s.publicURL)
	}
	return nil, summarizeBooking(moved), nil
}

type cancelInput struct {
	UID string `json:"uid"`
}

func (s schedulingTools) cancel(ctx context.Context, _ *mcp.CallToolRequest, in cancelInput) (*mcp.CallToolResult, bookingSummary, error) {
	b, err := s.loadBooking(ctx, in.UID)
	if err != nil {
		return nil, bookingSummary{}, err
	}
	if err := s.repo.CancelBooking(b.UID, b.ManageToken); err != nil {
		return nil, bookingSummary{}, errors.New("cannot cancel booking")
	}
	b, err = s.loadBooking(ctx, b.UID)
	if err != nil {
		return nil, bookingSummary{}, errors.New("booking cancelled but could not reload it")
	}
	if s.notifier != nil {
		sendCancellationNotification(ctx, s.repo, s.notifier, b, s.publicURL)
	}
	return nil, summarizeBooking(b), nil
}
