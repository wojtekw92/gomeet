package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/email"
	"gomeet/internal/sqlite"

	_ "github.com/mattn/go-sqlite3"
)

func TestRouterDoesNotMountLegacySlotsAndBookings(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	router := NewRouter(repo)

	for _, path := range []string{"/slots", "/bookings"} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d, body %s", path, recorder.Code, http.StatusNotFound, recorder.Body.String())
		}
	}

	eventRecorder := httptest.NewRecorder()
	router.ServeHTTP(eventRecorder, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots", nil))
	if eventRecorder.Code != http.StatusBadRequest {
		t.Fatalf("event slots status = %d, want %d, body %s", eventRecorder.Code, http.StatusBadRequest, eventRecorder.Body.String())
	}
}

func TestRouterServesHealthCheck(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.String() != "ok\n" {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), "ok\n")
	}
	for name, want := range map[string]string{
		"Referrer-Policy":        "strict-origin",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=()",
	} {
		if got := recorder.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestRouterServesFaviconWithout404(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
}

func TestRouterRootRedirectsToSetupBeforeFirstAdmin(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{adminCount: 0, adminCountSet: true})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if location := recorder.Header().Get("Location"); location != "/setup" {
		t.Fatalf("Location = %q, want /setup", location)
	}
}

func TestRouterDoesNotMountSetupWhenDisabled(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	router := NewRouterWithEmailConfig(repo, nil, RouterConfig{HTTPSetupEnabled: false})

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, "/setup", nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s /setup status = %d, want %d", method, recorder.Code, http.StatusNotFound)
		}
	}
}

func TestRouterMountsSetupWhenEnabled(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, nil, RouterConfig{HTTPSetupEnabled: true}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/setup", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /setup status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

func TestRouterRootRedirectsToLoginAfterSetup(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{adminCount: 1, adminCountSet: true})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if location := recorder.Header().Get("Location"); location != "/login" {
		t.Fatalf("Location = %q, want /login", location)
	}
}

func TestRouterRootRedirectsAuthenticatedMemberToFirstAccessibleWorkspace(t *testing.T) {
	repo := &workspaceRedirectRepository{recordingBookingRepository: &recordingBookingRepository{}, firstPageSlug: "sales"}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	addMemberSession(req, repo.recordingBookingRepository)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if location := recorder.Header().Get("Location"); location != "/app/pages/sales/workspace" {
		t.Fatalf("Location = %q, want member workspace", location)
	}
}

func TestRouterRootRedirectsAuthenticatedAdminToDefaultWorkspace(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
	if location := recorder.Header().Get("Location"); location != "/app/pages/default/workspace" {
		t.Fatalf("Location = %q, want default workspace", location)
	}
}

func TestRouterServesReadyCheck(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.String() != "ready\n" {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), "ready\n")
	}
}

func TestRouterReadyCheckFailsWhenDatabaseUnavailable(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{databaseErr: errors.New("database closed")})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if recorder.Body.String() != "not ready\n" {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), "not ready\n")
	}
}

func TestRouterReadyCheckFailsWhenMigrationsArePending(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{migrationCurrent: 19, migrationExpected: 20})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}

func TestRouterReadyCheckFailsWhenSchemaIsNewer(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{migrationCurrent: 21, migrationExpected: 20})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}

func TestRouterReadyCheckFailsWhenHistoricalMigrationRowIsMissing(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	if err := sqlite.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = 7`); err != nil {
		t.Fatalf("delete schema version: %v", err)
	}
	router := NewRouter(sqlite.NewBookingRepository(db))
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if recorder.Body.String() != "not ready\n" {
		t.Fatalf("body = %q, want %q", recorder.Body.String(), "not ready\n")
	}
}

func TestRouterServesProtectedWorkspaceAndAssets(t *testing.T) {
	repo := &recordingBookingRepository{}
	repo.events = []booking.EventConfig{{
		PageSlug:     "sales",
		HostUserUID:  "host_a",
		Slug:         "intro-call",
		Name:         "Intro Call",
		Timezone:     "Europe/Warsaw",
		Duration:     30 * time.Minute,
		SlotInterval: 30 * time.Minute,
		Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}}
	router := NewRouter(repo, "secret")

	workspaceRecorder := httptest.NewRecorder()
	workspaceRequest := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?date=2026-01-12", nil)
	addAdminSession(workspaceRequest, repo)
	router.ServeHTTP(workspaceRecorder, workspaceRequest)
	if workspaceRecorder.Code != http.StatusOK {
		t.Fatalf("workspace status = %d, body %s", workspaceRecorder.Code, workspaceRecorder.Body.String())
	}
	if !strings.Contains(workspaceRecorder.Body.String(), "data-workspace-switcher") || !strings.Contains(workspaceRecorder.Body.String(), "<h1>Sales</h1>") {
		t.Fatalf("workspace body = %s", workspaceRecorder.Body.String())
	}

	assetRecorder := httptest.NewRecorder()
	router.ServeHTTP(assetRecorder, httptest.NewRequest(http.MethodGet, "/ui/assets/style.css", nil))
	if assetRecorder.Code != http.StatusOK {
		t.Fatalf("asset status = %d, body %s", assetRecorder.Code, assetRecorder.Body.String())
	}
	if !strings.Contains(assetRecorder.Body.String(), "#F9F8F6") && !strings.Contains(assetRecorder.Body.String(), "#f9f8f6") {
		t.Fatalf("asset body missing palette: %s", assetRecorder.Body.String())
	}
}

func TestRouterProtectsWorkspace(t *testing.T) {
	repo := &recordingBookingRepository{}

	emptyTokenRecorder := httptest.NewRecorder()
	NewRouter(repo).ServeHTTP(emptyTokenRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil))
	if emptyTokenRecorder.Code != http.StatusSeeOther {
		t.Fatalf("empty token status = %d, want %d", emptyTokenRecorder.Code, http.StatusSeeOther)
	}

	missingAuthRecorder := httptest.NewRecorder()
	NewRouter(repo, "secret").ServeHTTP(missingAuthRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil))
	if missingAuthRecorder.Code != http.StatusSeeOther {
		t.Fatalf("missing auth status = %d, want %d", missingAuthRecorder.Code, http.StatusSeeOther)
	}

	wrongAuthRecorder := httptest.NewRecorder()
	wrongAuthRequest := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil)
	NewRouter(repo, "secret").ServeHTTP(wrongAuthRecorder, wrongAuthRequest)
	if wrongAuthRecorder.Code != http.StatusSeeOther {
		t.Fatalf("wrong auth status = %d, want %d", wrongAuthRecorder.Code, http.StatusSeeOther)
	}

	cookieRecorder := httptest.NewRecorder()
	cookieRequest := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil)
	addAdminSession(cookieRequest, repo)
	NewRouter(repo, "secret").ServeHTTP(cookieRecorder, cookieRequest)
	if cookieRecorder.Code != http.StatusOK {
		t.Fatalf("cookie auth status = %d, want %d, body %s", cookieRecorder.Code, http.StatusOK, cookieRecorder.Body.String())
	}

	nestedRecorder := httptest.NewRecorder()
	NewRouter(repo, "secret").ServeHTTP(nestedRecorder, httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/events/new", nil))
	if nestedRecorder.Code != http.StatusSeeOther {
		t.Fatalf("nested workspace status = %d, want %d", nestedRecorder.Code, http.StatusSeeOther)
	}
}

func TestRouterAllowsMemberAssignedWorkspaceOnly(t *testing.T) {
	repo := &recordingBookingRepository{pageAccessBySlug: map[string]bool{"sales": true}}
	router := NewRouter(repo, "secret")

	salesRequest := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace", nil)
	addMemberSession(salesRequest, repo)
	salesRecorder := httptest.NewRecorder()
	router.ServeHTTP(salesRecorder, salesRequest)
	if salesRecorder.Code != http.StatusOK {
		t.Fatalf("assigned workspace status = %d, want %d, body %s", salesRecorder.Code, http.StatusOK, salesRecorder.Body.String())
	}

	supportRequest := httptest.NewRequest(http.MethodGet, "/app/pages/support/workspace", nil)
	addMemberSession(supportRequest, repo)
	supportRecorder := httptest.NewRecorder()
	router.ServeHTTP(supportRecorder, supportRequest)
	if supportRecorder.Code != http.StatusForbidden {
		t.Fatalf("other workspace status = %d, want %d", supportRecorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsMemberAdminUsersAccess(t *testing.T) {
	repo := &recordingBookingRepository{pageAccessBySlug: map[string]bool{"sales": true}}
	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addMemberSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsMemberWorkspaceBookingActionsOutsideAssignedPage(t *testing.T) {
	routes := []struct {
		name string
		path string
	}{
		{name: "cancel", path: "/app/pages/support/workspace/bookings/uid_1/cancel"},
		{name: "confirm payment", path: "/app/pages/support/workspace/bookings/uid_1/confirm-payment"},
	}

	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			repo := &recordingBookingRepository{
				pageAccessBySlug: map[string]bool{"sales": true},
				listed: []booking.Booking{{
					UID:               "uid_1",
					PageSlug:          "support",
					Status:            booking.BookingStatusPending,
					PaymentStatus:     booking.PaymentStatusPending,
					PaymentProviderID: "manual_123",
					ExpiresAt:         time.Now().UTC().Add(time.Hour),
				}},
			}
			req := httptest.NewRequest(http.MethodPost, route.path, nil)
			addMemberSession(req, repo)
			recorder := httptest.NewRecorder()

			NewRouter(repo, "secret").ServeHTTP(recorder, req)

			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
			}
			if repo.forceUID != "" || repo.confirmProviderID != "" {
				t.Fatalf("booking action ran: forceUID=%q confirmProviderID=%q", repo.forceUID, repo.confirmProviderID)
			}
		})
	}
}

func TestAdminEmailTestRequiresSession(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`)))

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAdminEmailTestSendsAndRecordsSuccess(t *testing.T) {
	repo := &recordingBookingRepository{}
	notifier := email.NewNotifier(email.NoopSender{}, repo)
	req := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`))
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, &notifier, RouterConfig{SMTPConfigured: true}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if len(repo.emailSent) != 1 || repo.emailSent[0].kind != email.DeliveryTest || repo.emailSent[0].recipient != "ada@example.com" {
		t.Fatalf("email sent = %#v, want test delivery", repo.emailSent)
	}
}

func TestAdminEmailTestFailsClearlyWhenSMTPIsUnconfigured(t *testing.T) {
	repo := &recordingBookingRepository{}
	notifier := email.NewNotifier(email.NoopSender{}, repo)
	req := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`))
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, &notifier, RouterConfig{}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusServiceUnavailable, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"smtp_unconfigured"`) || !strings.Contains(recorder.Body.String(), "SMTP is not configured") {
		t.Fatalf("body = %s, want clear SMTP configuration error", recorder.Body.String())
	}
	if len(repo.emailSent) != 0 {
		t.Fatalf("email sent = %#v, want none", repo.emailSent)
	}
}

func TestAdminStatusRendersEmailTestForm(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{`method="post" action="/admin/email/test"`, `name="to"`, `value="admin@example.com"`, "Send SMTP test"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
}

func TestAdminEmailTestAcceptsFormPost(t *testing.T) {
	repo := &recordingBookingRepository{}
	notifier := email.NewNotifier(email.NoopSender{}, repo)
	form := url.Values{}
	form.Set("to", "ada@example.com")
	req := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, &notifier, RouterConfig{SMTPConfigured: true}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if location := recorder.Header().Get("Location"); location != "/admin/status" {
		t.Fatalf("Location = %q, want /admin/status", location)
	}
	if len(repo.emailSent) != 1 || repo.emailSent[0].kind != email.DeliveryTest || repo.emailSent[0].recipient != "ada@example.com" {
		t.Fatalf("email sent = %#v, want test delivery", repo.emailSent)
	}
}

func TestAdminEmailTestReturnsFailure(t *testing.T) {
	repo := &recordingBookingRepository{}
	notifier := email.NewNotifier(failingSender{}, repo)
	req := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`))
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, &notifier, RouterConfig{SMTPConfigured: true}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusInternalServerError, recorder.Body.String())
	}
	if len(repo.emailFailed) != 1 || repo.emailFailed[0].kind != email.DeliveryTest {
		t.Fatalf("email failures = %#v, want test failure", repo.emailFailed)
	}
}

func TestRouterWorkspaceCreateEventPersistsAndRedirects(t *testing.T) {
	repo := &recordingBookingRepository{}
	form := url.Values{}
	form.Set("slug", "demo")
	form.Set("host_user_uid", "host_a")
	form.Set("name", "Demo")
	form.Set("timezone", "Europe/Warsaw")
	form.Set("duration_minutes", "30")
	form.Set("slot_interval_minutes", "30")
	form.Set("buffer_before_minutes", "0")
	form.Set("buffer_after_minutes", "0")
	form.Set("min_notice_minutes", "0")
	form.Set("max_future_minutes", "43200")
	form.Add("availability_weekday", "Monday")
	form.Add("availability_start", "09:00")
	form.Add("availability_end", "10:00")
	request := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/events", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addAdminSession(request, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if recorder.Header().Get("Location") != "/app/pages/sales/workspace" {
		t.Fatalf("Location = %q", recorder.Header().Get("Location"))
	}
	if repo.eventConfig.PageSlug != "sales" || repo.eventConfig.Slug != "demo" || len(repo.eventConfig.Availability) != 1 {
		t.Fatalf("saved event config = %#v", repo.eventConfig)
	}
}

func TestRouterServesWorkspaceBookingDetail(t *testing.T) {
	start := time.Date(2026, time.January, 12, 9, 0, 0, 0, time.UTC)
	repo := &recordingBookingRepository{
		eventConfig: booking.EventConfig{PageSlug: "sales", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC"},
		listed: []booking.Booking{{
			UID:           "uid_1",
			PageSlug:      "sales",
			EventSlug:     "intro-call",
			CustomerName:  "Ada Lovelace",
			CustomerEmail: "ada@example.com",
			Start:         start,
			End:           start.Add(30 * time.Minute),
			CreatedAt:     start.Add(-24 * time.Hour),
		}},
	}
	req := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace/bookings/uid_1", nil)
	addAdminSession(req, repo)
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "Booking details") || !strings.Contains(recorder.Body.String(), "Ada Lovelace") {
		t.Fatalf("body missing booking detail: %s", recorder.Body.String())
	}
}

func TestRouterWorkspaceCalendarRoutesRequireAuth(t *testing.T) {
	routes := []struct {
		name   string
		method string
		path   string
	}{
		{name: "booking detail", method: http.MethodGet, path: "/app/pages/sales/workspace/bookings/uid_1"},
		{name: "save calendar", method: http.MethodPost, path: "/app/pages/sales/workspace/calendar"},
		{name: "sync calendar", method: http.MethodPost, path: "/app/pages/sales/workspace/calendar/sync"},
	}

	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()

			NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(route.method, route.path, nil))

			if recorder.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
			}
			if !strings.HasPrefix(recorder.Header().Get("Location"), "/login?next=") {
				t.Fatalf("Location = %q, want login redirect", recorder.Header().Get("Location"))
			}
		})
	}
}

func TestRouterWorkspaceCalendarRoutesRequireSameOrigin(t *testing.T) {
	routes := []struct {
		name string
		path string
	}{
		{name: "save calendar", path: "/app/pages/sales/workspace/calendar"},
		{name: "sync calendar", path: "/app/pages/sales/workspace/calendar/sync"},
	}

	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			repo := &recordingBookingRepository{}
			req := httptest.NewRequest(http.MethodPost, route.path, nil)
			req.AddCookie(adminSessionCookie(repo))
			recorder := httptest.NewRecorder()

			NewRouter(repo, "secret").ServeHTTP(recorder, req)

			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
			}
		})
	}
}

func TestRouterServesWorkspaceCalendarPostsWithSameOrigin(t *testing.T) {
	repo := &recordingBookingRepository{events: []booking.EventConfig{{PageSlug: "sales", HostUserUID: "host_a", Slug: "intro-call", Name: "Intro Call", Timezone: "UTC"}}}
	form := url.Values{}
	form.Set("calendar_url", "https://calendar.example/work.ics")
	form.Set("enabled", "on")
	saveReq := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar", strings.NewReader(form.Encode()))
	saveReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addAdminSession(saveReq, repo)
	saveRecorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(saveRecorder, saveReq)

	if saveRecorder.Code != http.StatusOK {
		t.Fatalf("save status = %d, want %d, body %s", saveRecorder.Code, http.StatusOK, saveRecorder.Body.String())
	}
	if len(repo.calendarSources) != 1 || repo.calendarSources[0].HostUserUID != "host_a" || repo.calendarSources[0].URL != "https://calendar.example/work.ics" || !repo.calendarSources[0].Enabled {
		t.Fatalf("calendar sources = %#v", repo.calendarSources)
	}

	repo.calendarSources = nil
	syncReq := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/calendar/sync", nil)
	addAdminSession(syncReq, repo)
	syncRecorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(syncRecorder, syncReq)

	if syncRecorder.Code != http.StatusBadRequest {
		t.Fatalf("sync status = %d, want %d, body %s", syncRecorder.Code, http.StatusBadRequest, syncRecorder.Body.String())
	}
	if !strings.Contains(syncRecorder.Body.String(), "Save an iCal URL before syncing.") {
		t.Fatalf("sync body missing calendar handler error: %s", syncRecorder.Body.String())
	}
}

func TestRouterRejectsProtectedPostWithoutSameOrigin(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`))
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsProtectedPostWithForeignOrigin(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("Origin", "http://evil.example")
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterAllowsProtectedPostWithSameOriginReferer(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("Referer", "http://"+req.Host+"/app/pages/default/workspace")
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusSeeOther)
	}
}

func TestRouterRejectsProtectedPostWithSchemeMismatch(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("Origin", "https://"+req.Host)
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterAllowsProtectedPostsFromPublicURLBehindProxy(t *testing.T) {
	tests := []struct {
		name    string
		repo    *recordingBookingRepository
		request func(*testing.T, *recordingBookingRepository) *http.Request
		want    int
	}{
		{
			name: "login",
			repo: &recordingBookingRepository{},
			request: func(t *testing.T, repo *recordingBookingRepository) *http.Request {
				t.Helper()
				form := url.Values{"email": {"admin@example.com"}, "password": {"secret"}}
				req := httptest.NewRequest(http.MethodPost, "http://app.internal/login", strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return req
			},
			want: http.StatusSeeOther,
		},
		{
			name: "setup",
			repo: &recordingBookingRepository{adminCount: 0, adminCountSet: true},
			request: func(t *testing.T, repo *recordingBookingRepository) *http.Request {
				t.Helper()
				form := url.Values{"email": {"admin@example.com"}, "name": {"Admin"}, "password": {"secret12"}}
				req := httptest.NewRequest(http.MethodPost, "http://app.internal/setup", strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return req
			},
			want: http.StatusSeeOther,
		},
		{
			name: "admin protected route",
			repo: &recordingBookingRepository{},
			request: func(t *testing.T, repo *recordingBookingRepository) *http.Request {
				t.Helper()
				req := httptest.NewRequest(http.MethodPost, "http://app.internal/admin/bookings/uid_1/cancel", nil)
				addAdminSession(req, repo)
				return req
			},
			want: http.StatusNoContent,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.request(t, tt.repo)
			req.Header.Set("Origin", "https://meet.example.com")
			recorder := httptest.NewRecorder()

			NewRouterWithEmailConfig(tt.repo, nil, RouterConfig{PublicURL: "https://meet.example.com", HTTPSetupEnabled: true}).ServeHTTP(recorder, req)

			if recorder.Code != tt.want {
				t.Fatalf("status = %d, want %d, body %s", recorder.Code, tt.want, recorder.Body.String())
			}
		})
	}
}

func TestRouterRejectsForeignOriginWhenPublicURLConfigured(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "http://app.internal/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Referer", "https://meet.example.com/app/pages/default/workspace")
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, nil, RouterConfig{PublicURL: "https://meet.example.com"}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsBackendOriginWhenPublicURLConfigured(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "http://app.internal/logout", nil)
	req.Header.Set("Origin", "http://app.internal")
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, nil, RouterConfig{PublicURL: "https://meet.example.com"}).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsProtectedPostWhenOriginForeignAndRefererSameOrigin(t *testing.T) {
	repo := &recordingBookingRepository{}
	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Referer", "http://"+req.Host+"/app/pages/default/workspace")
	req.AddCookie(adminSessionCookie(repo))
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsLoginPostWithoutSameOrigin(t *testing.T) {
	repo := &recordingBookingRepository{}
	form := url.Values{"email": {"admin@example.com"}, "password": {"secret"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterRejectsSetupPostWithoutSameOrigin(t *testing.T) {
	repo := &recordingBookingRepository{adminCount: 0, adminCountSet: true}
	form := url.Values{"email": {"admin@example.com"}, "name": {"Admin"}, "password": {"secret12"}}
	req := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

func TestRouterProtectedGetUnaffectedBySameOriginCheck(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	req := httptest.NewRequest(http.MethodGet, "/admin/events/intro-call", nil)
	addAdminSession(req, repo)
	req.Header.Del("Origin")
	recorder := httptest.NewRecorder()

	NewRouter(repo, "secret").ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
}

func TestRouterPublicBookingPostUnaffectedBySameOriginCheck(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	body := strings.NewReader("start_at=2027-01-04T09%3A00%3A00%2B01%3A00&customer_name=Ada+Lovelace&customer_email=ada%40example.com&customer_phone=%2B48123")
	req := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, req)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
}

func TestRouterDoesNotServeWorkspaceUnderPublicPages(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(&recordingBookingRepository{}, "secret").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/workspace", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func adminSessionCookie(repo *recordingBookingRepository) *http.Cookie {
	token := "test-session"
	if repo.sessions == nil {
		repo.sessions = map[string]auth.CurrentUser{}
	}
	repo.sessions[auth.HashSessionToken(token)] = auth.CurrentUser{ID: 1, Email: "admin@example.com", Name: "Admin", IsAdmin: true}
	return &http.Cookie{Name: sessionCookieName, Value: token}
}

func addMemberSession(req *http.Request, repo *recordingBookingRepository) {
	token := "test-member-session"
	if repo.sessions == nil {
		repo.sessions = map[string]auth.CurrentUser{}
	}
	repo.sessions[auth.HashSessionToken(token)] = auth.CurrentUser{ID: 2, Email: "member@example.com", Name: "Member", IsAdmin: false}
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	req.Header.Set("Origin", "http://"+req.Host)
}

func TestRouterKeepsPublicPageSlotsWorking(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	recorder := httptest.NewRecorder()

	NewRouter(&recordingBookingRepository{eventConfig: config}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/slots?date=2027-01-04", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	want := `{"slots":[{"start":"2027-01-04T09:00:00+01:00","end":"2027-01-04T09:30:00+01:00"},{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if recorder.Body.String() != want {
		t.Fatalf("body = %s, want %s", recorder.Body.String(), want)
	}
}

func TestRouterServesPublicBookingPageAndSlotPartial(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouter(repo)

	pageRecorder := httptest.NewRecorder()
	router.ServeHTTP(pageRecorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call?date=2027-01-04", nil))
	if pageRecorder.Code != http.StatusOK {
		t.Fatalf("page status = %d, body %s", pageRecorder.Code, pageRecorder.Body.String())
	}
	if !strings.Contains(pageRecorder.Body.String(), "Intro Call") || !strings.Contains(pageRecorder.Body.String(), "name=\"customer_email\"") {
		t.Fatalf("page body missing booking form: %s", pageRecorder.Body.String())
	}

	partialRecorder := httptest.NewRecorder()
	router.ServeHTTP(partialRecorder, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/booking-slots?date=2027-01-04", nil))
	if partialRecorder.Code != http.StatusOK {
		t.Fatalf("partial status = %d, body %s", partialRecorder.Code, partialRecorder.Body.String())
	}
	if strings.Contains(partialRecorder.Body.String(), "<!doctype html>") || !strings.Contains(partialRecorder.Body.String(), "2027-01-04T09:00:00+01:00") {
		t.Fatalf("partial body = %s", partialRecorder.Body.String())
	}
}

func TestRouterPublicBookingFormRedirectsToSuccess(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouter(repo)
	body := strings.NewReader("start_at=2027-01-04T09%3A00%3A00%2B01%3A00&customer_name=Ada+Lovelace&customer_email=ada%40example.com&customer_phone=%2B48123")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", body)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d bookings, want 1", len(repo.saved))
	}
	wantLocation := "/bookings/" + repo.saved[0].UID + "/success?token=" + repo.saved[0].ManageToken
	if recorder.Header().Get("Location") != wantLocation {
		t.Fatalf("Location = %q, want %q", recorder.Header().Get("Location"), wantLocation)
	}

	successRecorder := httptest.NewRecorder()
	router.ServeHTTP(successRecorder, httptest.NewRequest(http.MethodGet, wantLocation, nil))
	if successRecorder.Code != http.StatusOK {
		t.Fatalf("success status = %d, body %s", successRecorder.Code, successRecorder.Body.String())
	}
	if !strings.Contains(successRecorder.Body.String(), "You're booked") || !strings.Contains(successRecorder.Body.String(), "Ada Lovelace") || !strings.Contains(successRecorder.Body.String(), "/bookings/"+repo.saved[0].UID+"/manage?token="+repo.saved[0].ManageToken) {
		t.Fatalf("success body = %s", successRecorder.Body.String())
	}
}

func TestRouterPublicBookingSuccessWrongTokenNotFound(t *testing.T) {
	repo := &recordingBookingRepository{listed: []booking.Booking{{
		UID:           "uid_1",
		ManageToken:   "right",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         time.Date(2026, time.July, 13, 9, 0, 0, 0, time.UTC),
		End:           time.Date(2026, time.July, 13, 9, 30, 0, 0, time.UTC),
	}}}
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/bookings/uid_1/success?token=wrong", nil))

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
}

func TestRouterKeepsPageEventJSONBookingsWorking(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	repo := &recordingBookingRepository{eventConfig: config}
	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	recorder := httptest.NewRecorder()

	NewRouter(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"checkout_url":"/payments/manual/`) {
		t.Fatalf("body = %s, want JSON checkout_url", recorder.Body.String())
	}
}

func TestRouterUsesPublicURLForPageEventJSONBookingResponse(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	recorder := httptest.NewRecorder()

	NewRouterWithEmailConfig(repo, nil, RouterConfig{PublicURL: "https://meet.example.com/"}).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"manage_url":"https://meet.example.com/bookings/`) || !strings.Contains(recorder.Body.String(), `/manage?token=`) {
		t.Fatalf("body = %s, want absolute manage_url", recorder.Body.String())
	}
}

func TestRouterLimitsBookingCreationPerClientAndEvent(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		contentType string
		body        string
		wantSuccess int
	}{
		{
			name:        "default page JSON",
			path:        "/events/intro-call/bookings",
			contentType: "application/json",
			body:        eventBookingRequestBody(),
			wantSuccess: http.StatusCreated,
		},
		{
			name:        "page JSON",
			path:        "/pages/sales/events/intro-call/bookings",
			contentType: "application/json",
			body:        eventBookingRequestBody(),
			wantSuccess: http.StatusCreated,
		},
		{
			name:        "public form",
			path:        "/pages/sales/events/intro-call/book",
			contentType: "application/x-www-form-urlencoded",
			body:        "start_at=2027-01-04T09%3A00%3A00%2B01%3A00&customer_name=Ada+Lovelace&customer_email=ada%40example.com",
			wantSuccess: http.StatusSeeOther,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := publicEventConfig()
			if strings.HasPrefix(tt.path, "/pages/") {
				config.PageSlug = "sales"
			}
			repo := &recordingBookingRepository{eventConfig: config}
			router := NewRouter(repo)

			for i := 0; i < 5; i++ {
				recorder := serveRequest(t, router, http.MethodPost, tt.path, tt.contentType, tt.body, "192.0.2.10:1234", "")
				if recorder.Code != tt.wantSuccess {
					t.Fatalf("request %d status = %d, want %d, body %s", i+1, recorder.Code, tt.wantSuccess, recorder.Body.String())
				}
			}

			recorder := serveRequest(t, router, http.MethodPost, tt.path, tt.contentType, tt.body, "192.0.2.10:1234", "")
			assertJSONError(t, recorder, http.StatusTooManyRequests, "rate_limited", "too many requests")
			if len(repo.saved) != 5 {
				t.Fatalf("saved bookings = %d, want 5", len(repo.saved))
			}
		})
	}
}

func TestRouterSharesPageBookingQuotaAcrossHTMLAndJSON(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouter(repo)

	for i := 0; i < 4; i++ {
		recorder := serveRequest(t, router, http.MethodPost, "/pages/sales/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "192.0.2.10:1234", "")
		if recorder.Code != http.StatusCreated {
			t.Fatalf("JSON request %d status = %d, want %d, body %s", i+1, recorder.Code, http.StatusCreated, recorder.Body.String())
		}
	}
	form := "start_at=2027-01-04T09%3A00%3A00%2B01%3A00&customer_name=Ada+Lovelace&customer_email=ada%40example.com"
	if recorder := serveRequest(t, router, http.MethodPost, "/pages/sales/events/intro-call/book", "application/x-www-form-urlencoded", form, "192.0.2.10:1234", ""); recorder.Code != http.StatusSeeOther {
		t.Fatalf("form status = %d, want %d, body %s", recorder.Code, http.StatusSeeOther, recorder.Body.String())
	}

	recorder := serveRequest(t, router, http.MethodPost, "/pages/sales/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "192.0.2.10:1234", "")
	assertJSONError(t, recorder, http.StatusTooManyRequests, "rate_limited", "too many requests")
}

func TestRouterGETTrafficDoesNotConsumeBookingQuota(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouter(repo)

	for i := 0; i < 120; i++ {
		recorder := serveRequest(t, router, http.MethodGet, "/pages/sales/events/intro-call/slots?date=2027-01-04", "", "", "192.0.2.10:1234", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET request %d status = %d, want %d, body %s", i+1, recorder.Code, http.StatusOK, recorder.Body.String())
		}
	}

	for i := 0; i < 5; i++ {
		recorder := serveRequest(t, router, http.MethodPost, "/pages/sales/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "192.0.2.10:1234", "")
		if recorder.Code != http.StatusCreated {
			t.Fatalf("booking request %d status = %d, want %d, body %s", i+1, recorder.Code, http.StatusCreated, recorder.Body.String())
		}
	}
}

func TestRouterSeparatesForwardedClientsBehindTrustedProxy(t *testing.T) {
	config := publicEventConfig()
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouterWithEmailConfig(repo, nil, RouterConfig{TrustedProxyCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})

	for _, client := range []string{"198.51.100.1", "198.51.100.2"} {
		for i := 0; i < 5; i++ {
			recorder := serveRequest(t, router, http.MethodPost, "/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "10.0.0.2:1234", client)
			if recorder.Code != http.StatusCreated {
				t.Fatalf("client %s request %d status = %d, want %d, body %s", client, i+1, recorder.Code, http.StatusCreated, recorder.Body.String())
			}
		}
		recorder := serveRequest(t, router, http.MethodPost, "/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "10.0.0.2:1234", client)
		if recorder.Code != http.StatusTooManyRequests {
			t.Fatalf("client %s over-limit status = %d, want %d", client, recorder.Code, http.StatusTooManyRequests)
		}
	}
}

func TestRouterIgnoresForwardedForFromUntrustedPeer(t *testing.T) {
	repo := &recordingBookingRepository{eventConfig: publicEventConfig()}
	router := NewRouterWithEmailConfig(repo, nil, RouterConfig{TrustedProxyCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})

	for i := 0; i < 5; i++ {
		recorder := serveRequest(t, router, http.MethodPost, "/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "203.0.113.9:1234", "198.51.100."+string(rune('1'+i)))
		if recorder.Code != http.StatusCreated {
			t.Fatalf("request %d status = %d, want %d, body %s", i+1, recorder.Code, http.StatusCreated, recorder.Body.String())
		}
	}
	recorder := serveRequest(t, router, http.MethodPost, "/events/intro-call/bookings", "application/json", eventBookingRequestBody(), "203.0.113.9:1234", "198.51.100.99")
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed request status = %d, want %d", recorder.Code, http.StatusTooManyRequests)
	}
}

func TestRouterRejectsOversizedStateChangingBodiesBeforeSideEffects(t *testing.T) {
	tests := []struct {
		name                string
		path                string
		contentType         string
		assertNoSideEffects func(*testing.T, *recordingBookingRepository)
	}{
		{
			name:        "public booking",
			path:        "/pages/sales/events/intro-call/book",
			contentType: "application/x-www-form-urlencoded",
			assertNoSideEffects: func(t *testing.T, repo *recordingBookingRepository) {
				t.Helper()
				if len(repo.saved) != 0 {
					t.Fatalf("saved bookings = %d, want 0", len(repo.saved))
				}
			},
		},
		{
			name:        "login",
			path:        "/login",
			contentType: "application/x-www-form-urlencoded",
			assertNoSideEffects: func(t *testing.T, repo *recordingBookingRepository) {
				t.Helper()
				if len(repo.sessions) != 0 {
					t.Fatalf("sessions = %d, want 0", len(repo.sessions))
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := publicEventConfig()
			config.PageSlug = "sales"
			repo := &recordingBookingRepository{eventConfig: config}
			router := NewRouter(repo)
			recorder := serveRequest(t, router, http.MethodPost, tt.path, tt.contentType, strings.Repeat("x", maxRequestBodyBytes+1), "192.0.2.10:1234", "")

			if recorder.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusRequestEntityTooLarge, recorder.Body.String())
			}
			tt.assertNoSideEffects(t, repo)
		})
	}
}

func TestRouterRejectsOversizedChunkedBody(t *testing.T) {
	config := publicEventConfig()
	config.PageSlug = "sales"
	repo := &recordingBookingRepository{eventConfig: config}
	router := NewRouter(repo)
	req := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", strings.NewReader(strings.Repeat("x", maxRequestBodyBytes+1)))
	req.ContentLength = -1
	req.TransferEncoding = []string{"chunked"}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, http.StatusRequestEntityTooLarge, recorder.Body.String())
	}
	if len(repo.saved) != 0 {
		t.Fatalf("saved bookings = %d, want 0", len(repo.saved))
	}
}

func TestHealthCheckMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	router := NewRouter(&recordingBookingRepository{})
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/healthz", nil))

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
	if recorder.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("Allow = %q, want %q", recorder.Header().Get("Allow"), http.MethodGet)
	}
}

func validBookingJSON(extra string) string {
	return `{
		` + extra + `
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"date": "2026-01-12",
		"timezone": "Europe/Warsaw",
		"duration_minutes": 30,
		"slot_interval_minutes": 30,
		"min_notice_until": "2026-01-11T00:00:00+01:00",
		"max_future_until": "2026-02-11T00:00:00+01:00",
		"availability": [
			{"weekday": "Monday", "start": "09:00", "end": "10:00"}
		]
	}`
}

func eventBookingRequestBody() string {
	return `{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`
}

func serveRequest(t *testing.T, handler http.Handler, method, path, contentType, body, remoteAddr, forwardedFor string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder
}
