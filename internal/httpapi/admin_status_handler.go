package httpapi

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
	"gomeet/internal/webui"
)

type migrationVersionRepository interface {
	MigrationVersion() (int, error)
}

type databaseCheckRepository interface {
	CheckDatabase() error
}

type migrationStateRepository interface {
	MigrationState() (int, int, error)
}

type emailDeliveryCountRepository interface {
	CountEmailDeliveriesByStatus() (map[string]int, error)
}

type oldestEmailDeliveryRepository interface {
	OldestEmailDeliveriesByStatus() (map[string]time.Time, error)
}

type staleEmailDeliveryRepository interface {
	CountStaleInProgressEmailDeliveries(before time.Time) (int, error)
}

type recentEmailDeliveryResultRepository interface {
	ListLastEmailDeliveryResults() ([]email.Delivery, error)
}

type pendingPaidHoldCountRepository interface {
	CountPendingPaidHolds(now time.Time) (int, error)
}

type calendarSyncFailureRepository interface {
	ListRecentCalendarSyncFailures(limit int) ([]calendar.Source, error)
}

type calendarSyncFailureCountRepository interface {
	CountCalendarSyncFailures() (int, error)
}

type calendarSyncWarningRepository interface {
	ListCalendarSyncWarnings(limit int, staleBefore time.Time) ([]calendar.Source, error)
}

const defaultCalendarFreshnessThreshold = 24 * time.Hour

type onboardingRepository interface {
	ListEventConfigsByPageSlug(pageSlug string) ([]booking.EventConfig, error)
	ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error)
	ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error)
}

func NewAdminStatusHandler(repo any, config RouterConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		page := buildAdminStatusPage(repo, config)
		workspaceSlug := strings.TrimSpace(r.URL.Query().Get("workspace"))
		if workspaceSlug == "" {
			workspaceSlug = "default"
		}
		page.WorkspaceURL = "/app/pages/" + url.PathEscape(workspaceSlug) + "/workspace"
		page.UsersURL = "/admin/users?workspace=" + url.QueryEscape(workspaceSlug)
		if user, ok := auth.CurrentUserFromContext(r.Context()); ok {
			page.EmailTestRecipient = user.Email
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = webui.AdminStatusPageView(page).Render(r.Context(), w)
	})
}

func buildAdminStatusPage(repo any, config RouterConfig) webui.AdminStatusPage {
	page := webui.AdminStatusPage{
		DatabaseStatus:          "Unavailable",
		MigrationVersion:        "Unavailable",
		MigrationStatus:         "Unavailable",
		BuildInfo:               buildInfo(config.Version),
		PublicURLStatus:         configuredLabel(strings.TrimSpace(config.PublicURL) != ""),
		SecureCookiesStatus:     enabledLabel(config.SecureCookies),
		SMTPStatus:              configuredLabel(config.SMTPConfigured),
		GoogleCalendarStatus:    configuredLabel(config.GoogleOAuth.Configured()),
		ProductionWarnings:      productionWarnings(config),
		EmailWorkerStatus:       disabledLabel(config.EmailWorkerDisabled),
		EmailWorkerConfig:       emailWorkerConfigLabel(config),
		EmailWorkerLastRun:      lastRunLabel(config.EmailWorkerLastRun),
		EmailWorkerFreshness:    workerFreshnessLabel(config.EmailWorkerDisabled, config.EmailWorkerInterval, config.EmailWorkerLastRun),
		PaidExpiryStatus:        disabledLabel(config.PendingPaidBookingExpiryInterval <= 0),
		PaidExpiryConfig:        intervalLabel(config.PendingPaidBookingExpiryInterval),
		PaidExpiryLastRun:       lastRunLabel(config.PendingPaidBookingExpiryLastRun),
		PaidExpiryFreshness:     workerFreshnessLabel(config.PendingPaidBookingExpiryInterval <= 0, config.PendingPaidBookingExpiryInterval, config.PendingPaidBookingExpiryLastRun),
		CalendarWorkerStatus:    disabledLabel(config.CalendarSyncInterval <= 0),
		CalendarWorkerConfig:    intervalLabel(config.CalendarSyncInterval),
		CalendarWorkerLastRun:   lastRunLabel(config.CalendarSyncLastRun),
		CalendarWorkerFreshness: workerFreshnessLabel(config.CalendarSyncInterval <= 0, config.CalendarSyncInterval, config.CalendarSyncLastRun),
		CalendarWarningsNote:    "Unavailable",
		CalendarFailuresNote:    "Unavailable",
	}
	page.Onboarding = buildAdminOnboardingChecklist(repo, config)
	page.ReadinessTitle, page.ReadinessCopy = adminReadinessSummary(page.Onboarding)

	if checkRepo, ok := repo.(databaseCheckRepository); ok {
		if err := checkRepo.CheckDatabase(); err == nil {
			page.DatabaseStatus = "Connected"
		}
	}
	if stateRepo, ok := repo.(migrationStateRepository); ok {
		current, expected, err := stateRepo.MigrationState()
		if err == nil {
			page.MigrationVersion = fmt.Sprintf("%d of %d", current, expected)
			page.MigrationStatus = migrationReadinessLabel(current, expected)
		}
	} else if versionRepo, ok := repo.(migrationVersionRepository); ok {
		version, err := versionRepo.MigrationVersion()
		if err == nil {
			page.MigrationVersion = fmt.Sprintf("%d", version)
			page.MigrationStatus = "Current version loaded"
		}
	}
	if countRepo, ok := repo.(emailDeliveryCountRepository); ok {
		counts, err := countRepo.CountEmailDeliveriesByStatus()
		if err == nil {
			page.EmailCountsAvailable = true
			page.EmailPendingCount = fmt.Sprintf("%d", counts[email.DeliveryStatusPending])
			page.EmailRetryableCount = fmt.Sprintf("%d", counts[email.DeliveryStatusRetryable])
			page.EmailInProgressCount = fmt.Sprintf("%d", counts[email.DeliveryStatusInProgress])
			page.EmailFailedCount = fmt.Sprintf("%d", counts[email.DeliveryStatusFailed])
		}
	}
	if oldestRepo, ok := repo.(oldestEmailDeliveryRepository); ok {
		oldest, err := oldestRepo.OldestEmailDeliveriesByStatus()
		if err == nil {
			now := time.Now().UTC()
			page.EmailOldestPending = formatOptionalStatusTime(oldest[email.DeliveryStatusPending], now)
			page.EmailOldestRetryable = formatOptionalStatusTime(oldest[email.DeliveryStatusRetryable], now)
			page.EmailOldestInProgress = formatOptionalStatusTime(oldest[email.DeliveryStatusInProgress], now)
		}
	}
	if staleRepo, ok := repo.(staleEmailDeliveryRepository); ok {
		staleTimeout := config.EmailDeliveryStaleTimeout
		if staleTimeout <= 0 {
			staleTimeout = email.DefaultDeliveryStaleTimeout
		}
		count, err := staleRepo.CountStaleInProgressEmailDeliveries(time.Now().UTC().Add(-staleTimeout))
		if err == nil {
			page.EmailStaleCount = fmt.Sprintf("%d", count)
		}
	}
	if recentRepo, ok := repo.(recentEmailDeliveryResultRepository); ok {
		deliveries, err := recentRepo.ListLastEmailDeliveryResults()
		if err == nil {
			page.EmailResultsNote = "No sent or failed deliveries recorded yet."
			for _, delivery := range deliveries {
				page.EmailResults = append(page.EmailResults, webui.AdminEmailDeliveryResult{
					Kind:      delivery.Kind,
					Recipient: delivery.Recipient,
					Status:    delivery.Status,
					When:      adminEmailDeliveryResultTime(delivery),
					Error:     delivery.Error,
				})
			}
		}
	}
	if holdRepo, ok := repo.(pendingPaidHoldCountRepository); ok {
		count, err := holdRepo.CountPendingPaidHolds(time.Now().UTC())
		if err == nil {
			page.PendingHoldsAvailable = true
			page.PendingHoldsCount = fmt.Sprintf("%d", count)
		}
	}
	freshnessThreshold := config.CalendarFreshnessThreshold
	if freshnessThreshold <= 0 {
		freshnessThreshold = defaultCalendarFreshnessThreshold
	}
	if warningRepo, ok := repo.(calendarSyncWarningRepository); ok {
		sources, err := warningRepo.ListCalendarSyncWarnings(10, time.Now().UTC().Add(-freshnessThreshold))
		if err == nil {
			page.CalendarWarningsNote = fmt.Sprintf("No enabled calendar sources need attention. Freshness threshold: %s.", freshnessThreshold)
			for _, source := range sources {
				page.CalendarWarnings = append(page.CalendarWarnings, webui.AdminCalendarWarning{
					HostUserUID:        source.HostUserUID,
					Name:               source.Name,
					LastSuccessfulSync: adminCalendarLastSyncLabel(source.LastSuccessfulSyncAt),
					LastFailedSync:     adminCalendarLastSyncLabel(source.LastFailedSyncAt),
					Warning:            adminCalendarWarning(source, freshnessThreshold),
				})
			}
		}
	}
	if failureRepo, ok := repo.(calendarSyncFailureRepository); ok {
		sources, err := failureRepo.ListRecentCalendarSyncFailures(5)
		if err == nil {
			page.CalendarFailuresNote = "No recent sync failures."
			for _, source := range sources {
				page.CalendarFailures = append(page.CalendarFailures, webui.AdminCalendarFailure{
					HostUserUID: source.HostUserUID,
					Name:        source.Name,
					LastSync:    adminCalendarLastSyncLabel(source.LastFailedSyncAt),
					Result:      source.LastFailedSyncResult,
				})
			}
		}
	}
	if failureCountRepo, ok := repo.(calendarSyncFailureCountRepository); ok {
		count, err := failureCountRepo.CountCalendarSyncFailures()
		if err == nil {
			page.CalendarFailureCount = fmt.Sprintf("%d", count)
		}
	}

	return page
}

func adminEmailDeliveryResultTime(delivery email.Delivery) string {
	when := delivery.SentAt
	if when.IsZero() {
		when = delivery.LastAttemptAt
	}
	if when.IsZero() {
		when = delivery.CreatedAt
	}
	if when.IsZero() {
		return "Unknown"
	}
	return when.Format("2006-01-02 15:04")
}

func adminCalendarLastSyncLabel(lastSyncAt time.Time) string {
	if lastSyncAt.IsZero() {
		return "Never synced"
	}
	return lastSyncAt.Format("2006-01-02 15:04")
}

func adminCalendarWarning(source calendar.Source, threshold time.Duration) string {
	if source.LastSuccessfulSyncAt.IsZero() {
		if !source.LastFailedSyncAt.IsZero() {
			return "Last sync failed and no successful sync has completed; public availability does not include this calendar until automatic sync succeeds."
		}
		return "Enabled source has never synced; public availability does not include this calendar until automatic sync succeeds."
	}
	if !source.LastFailedSyncAt.IsZero() && source.LastFailedSyncAt.After(source.LastSuccessfulSyncAt) {
		return "Last sync failed; availability may be stale until automatic sync succeeds."
	}
	return fmt.Sprintf("Last successful sync is older than %s; availability may be stale until sync succeeds.", threshold)
}

func buildAdminOnboardingChecklist(repo any, config RouterConfig) []webui.OnboardingChecklistItem {
	smtpVerified := config.SMTPConfigured && adminSMTPVerified(repo)
	items := []webui.OnboardingChecklistItem{
		adminChecklistItem("Public URL configured", "Set GOMEET_PUBLIC_URL to the public HTTPS origin used in emails and shared links.", strings.TrimSpace(config.PublicURL) != "", "Configured", "/admin/status#deployment-health"),
		adminChecklistItem("Secure cookies configured", "Set GOMEET_SECURE_COOKIES=true when users access GoMeet over HTTPS.", config.SecureCookies, "Configured", "/admin/status#deployment-health"),
		adminChecklistItem("SMTP verified", "Configured means SMTP settings are present; verified means a test booking or email test has sent at least one delivery.", smtpVerified, "Verified", "/admin/email/test"),
	}
	if !smtpVerified && config.SMTPConfigured {
		items[2].Status = "Configured"
		items[2].Done = false
	}

	onboardingRepo, ok := repo.(onboardingRepository)
	if !ok {
		return append(items,
			adminChecklistItem("First event created", "Create one real booking link with availability.", false, "Verified", "/app/pages/default/workspace/events/new"),
			adminChecklistItem("Signed-out test booking completed", "Open the public link and complete one test booking as an invitee.", false, "Verified", "/app/pages/default/workspace"),
			webui.OnboardingChecklistItem{Label: "Calendar sync", Detail: "No calendar data available. Add an iCal source only if external busy time should block slots.", Status: "Not needed", Done: true, URL: "/app/pages/default/workspace#calendar-sync"},
			webui.OnboardingChecklistItem{Label: "Paid flow", Detail: "No paid events detected.", Status: "Not needed", Done: true},
		)
	}

	const pageSlug = "default"
	configs, _ := onboardingRepo.ListEventConfigsByPageSlug(pageSlug)
	hostUserUID := "system"
	if len(configs) > 0 && strings.TrimSpace(configs[0].HostUserUID) != "" {
		hostUserUID = configs[0].HostUserUID
	}
	sources, _ := onboardingRepo.ListCalendarSourcesForHost(hostUserUID)
	now := time.Now().UTC()
	bookings, _ := onboardingRepo.ListBookingsForPage(pageSlug, now.AddDate(-1, 0, 0), now.AddDate(1, 0, 0))

	paidEvents := false
	paidFlowTested := true
	for _, config := range configs {
		if config.Paid {
			paidEvents = true
			paidFlowTested = false
			break
		}
	}
	if paidEvents {
		for _, b := range bookings {
			if b.PaymentStatus == booking.PaymentStatusPaid {
				paidFlowTested = true
				break
			}
		}
	}

	calendarUsed := false
	calendarSynced := false
	for _, source := range sources {
		if source.Enabled {
			calendarUsed = true
		}
		if source.Enabled && !source.LastSuccessfulSyncAt.IsZero() {
			calendarSynced = true
			break
		}
	}

	bookingURL := "/app/pages/default/workspace"
	if len(configs) > 0 {
		bookingURL = "/pages/default/events/" + configs[0].Slug
	}
	items = append(items,
		adminChecklistItem("First event created", "Create one real booking link with availability.", len(configs) > 0, "Verified", "/app/pages/default/workspace/events/new"),
		adminChecklistItem("Signed-out test booking completed", "Open the public link and complete one test booking as an invitee.", hasAdminConfirmedBooking(bookings), "Verified", bookingURL),
	)
	if calendarUsed {
		items = append(items, adminChecklistItem("Calendar sync verified", "Run sync for enabled iCal sources so external busy time blocks public slots.", calendarSynced, "Verified", "/app/pages/default/workspace#calendar-sync"))
	} else {
		items = append(items, webui.OnboardingChecklistItem{Label: "Calendar sync", Detail: "No enabled calendar sources saved. Add one only if external busy time should block slots.", Status: "Not needed", Done: true, URL: "/app/pages/default/workspace#calendar-sync"})
	}
	if paidEvents {
		items = append(items, adminChecklistItem("Paid flow rehearsed", "Book a paid event and confirm the manual payment as an admin.", paidFlowTested, "Verified", bookingURL))
	} else {
		items = append(items, webui.OnboardingChecklistItem{Label: "Paid flow", Detail: "No paid events exist yet.", Status: "Not needed", Done: true})
	}

	return items
}

func adminChecklistItem(label, detail string, done bool, doneStatus, itemURL string) webui.OnboardingChecklistItem {
	status := "Not ready"
	if done {
		status = doneStatus
	}
	return webui.OnboardingChecklistItem{Label: label, Detail: detail, Status: status, Done: done, URL: itemURL}
}

func adminSMTPVerified(repo any) bool {
	if recentRepo, ok := repo.(recentEmailDeliveryResultRepository); ok {
		deliveries, err := recentRepo.ListLastEmailDeliveryResults()
		if err == nil {
			for _, delivery := range deliveries {
				if delivery.Status == email.DeliveryStatusSent {
					return true
				}
			}
		}
	}
	if countRepo, ok := repo.(emailDeliveryCountRepository); ok {
		counts, err := countRepo.CountEmailDeliveriesByStatus()
		return err == nil && counts[email.DeliveryStatusSent] > 0
	}
	return false
}

func hasAdminConfirmedBooking(bookings []booking.Booking) bool {
	for _, b := range bookings {
		if b.Status == booking.BookingStatusConfirmed {
			return true
		}
	}
	return false
}

func adminReadinessSummary(items []webui.OnboardingChecklistItem) (string, string) {
	for _, item := range items {
		if !item.Done {
			return "Application setup incomplete", "Finish the in-app checklist before sending booking links to real invitees."
		}
	}
	return "Application setup ready", "In-app checks are complete. Production still requires verified HTTPS, edge protection, backup and restore, monitoring, and rollback evidence."
}

func configuredLabel(configured bool) string {
	if configured {
		return "Configured"
	}
	return "Not configured"
}

func enabledLabel(enabled bool) string {
	if enabled {
		return "Enabled"
	}
	return "Disabled"
}

func disabledLabel(disabled bool) string {
	if disabled {
		return "Disabled"
	}
	return "Enabled"
}

func productionWarnings(config RouterConfig) []string {
	warnings := []string{}
	if strings.TrimSpace(config.PublicURL) == "" {
		warnings = append(warnings, "Missing public URL: set GOMEET_PUBLIC_URL before sending customer emails.")
	}
	if !config.SecureCookies {
		warnings = append(warnings, "Secure cookies disabled: set GOMEET_SECURE_COOKIES=true when serving over HTTPS.")
	}
	if !config.SMTPConfigured {
		warnings = append(warnings, "SMTP missing: configure SMTP before relying on booking email delivery.")
	}
	return warnings
}

func migrationReadinessLabel(current, expected int) string {
	if expected <= 0 {
		return "Unknown"
	}
	if current >= expected {
		return "Ready"
	}
	return fmt.Sprintf("Pending migrations (%d behind)", expected-current)
}

func workerFreshnessLabel(disabled bool, interval time.Duration, lastRun func() time.Time) string {
	if disabled {
		return "Disabled"
	}
	if lastRun == nil {
		return "Unavailable"
	}
	value := lastRun()
	if value.IsZero() {
		return "Never run"
	}
	if interval <= 0 {
		return "No interval configured"
	}
	now := time.Now().UTC()
	if value.After(now) || now.Sub(value) <= interval*3 {
		return "Fresh"
	}
	return "Stale"
}

func buildInfo(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return "development"
	}
	return version
}

func emailWorkerConfigLabel(config RouterConfig) string {
	parts := []string{intervalLabel(config.EmailWorkerInterval)}
	if config.EmailWorkerBatchSize > 0 {
		parts = append(parts, fmt.Sprintf("batch %d", config.EmailWorkerBatchSize))
	}
	return strings.Join(parts, ", ")
}

func intervalLabel(interval time.Duration) string {
	if interval <= 0 {
		return "Disabled"
	}
	return interval.String()
}

func lastRunLabel(lastRun func() time.Time) string {
	if lastRun == nil {
		return "Unavailable"
	}
	value := lastRun()
	if value.IsZero() {
		return "Never"
	}
	return value.UTC().Format("2006-01-02 15:04")
}

func formatOptionalStatusTime(value time.Time, now time.Time) string {
	if value.IsZero() {
		return "None"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if value.After(now) {
		return value.UTC().Format("2006-01-02 15:04") + " (0s old)"
	}
	return fmt.Sprintf("%s (%s old)", value.UTC().Format("2006-01-02 15:04"), now.Sub(value).Round(time.Second))
}
