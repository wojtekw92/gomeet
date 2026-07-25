package webui

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
)

const defaultWorkspaceCalendarSourceName = "ical"

type Repository interface {
	ListEventConfigsByPageSlug(pageSlug string) ([]booking.EventConfig, error)
	LoadEventConfigByPageSlug(pageSlug, eventSlug string) (booking.EventConfig, error)
	CreateEventConfig(booking.EventConfig) error
	SaveEventConfig(booking.EventConfig) error
	BusyWindowsForHost(hostUserUID string, start, end time.Time) ([]booking.TimeRange, error)
	ListBookingsForPage(pageSlug string, start, end time.Time) ([]booking.Booking, error)
	LoadBookingByUID(uid string) (booking.Booking, error)
	LoadPaymentEventsForBooking(bookingUID string) ([]booking.PaymentEvent, error)
	ForceCancelBooking(uid, actorUID, actorEmail string) error
	ConfirmPaidBooking(providerID string, paidAt time.Time, actorUID, actorEmail string) (booking.Booking, error)
	LoadUserEmailByUID(uid string) (string, error)
	ExpirePendingPaidBookings(now time.Time) (int64, error)
	SaveCalendarSource(calendar.Source) (calendar.Source, error)
	ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error)
	SaveCalendarSyncResult(calendar.Source) error
	ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error
}

type PublicRepository interface {
	Repository
	BusyWindows(start, end time.Time) ([]booking.TimeRange, error)
	SaveBooking(booking.Booking) error
	RescheduleBooking(uid, manageToken string, start, end time.Time) (booking.Booking, error)
	LoadBookingByUIDAndManageToken(uid, manageToken string) (booking.Booking, error)
}

type Workspace struct {
	PageSlug          string
	Date              string
	EventCount        string
	ReadinessTitle    string
	ReadinessCopy     string
	Events            []EventCard
	Onboarding        []OnboardingChecklistItem
	Preview           Preview
	PreviewURL        string
	Scheduled         []ScheduledBooking
	PendingHolds      []ScheduledBooking
	ScheduledView     string
	ScheduledTitle    string
	ScheduledEmpty    string
	ScheduledWeekURL  string
	ScheduledMonthURL string
	ScheduledNextURL  string
	ScheduledPrevURL  string
	ScheduledUpcoming string
	Calendar          CalendarSync
	CanManageAdmin    bool
}

type CalendarSync struct {
	HostUserUID       string
	URL               string
	Enabled           bool
	Status            string
	LastSync          string
	ImportedBusyCount string
	SaveAction        string
	SyncAction        string
	Sources           []CalendarSource
	Message           string
	Error             string
}

type CalendarSource struct {
	Name               string
	URL                string
	Enabled            bool
	Status             string
	LastSync           string
	LastSuccessfulSync string
	LastFailedSync     string
	ImportedBusyCount  string
	Warning            string
}

type EventCard struct {
	Name        string
	Description string
	Slug        string
	Duration    string
	Timezone    string
	BookingPath string
	PublicURL   string
	EditURL     string
}

type EventFormPage struct {
	PageSlug        string
	Title           string
	Action          string
	Form            EventForm
	Error           string
	TimezoneOptions []string
}

type EventForm struct {
	Slug                string
	HostUserUID         string
	Name                string
	Description         string
	Location            string
	InviteeQuestion     string
	InviteeDefault      string
	Timezone            string
	DurationMinutes     string
	SlotIntervalMinutes string
	BufferBeforeMinutes string
	BufferAfterMinutes  string
	MinNoticeMinutes    string
	MaxFutureMinutes    string
	Paid                bool
	PriceCents          string
	Currency            string
	PaymentTTLMinutes   string
	PaymentInstructions string
	Availability        []AvailabilityFormRow
	AvailabilityDays    []AvailabilityDay
}

type AvailabilityDay struct {
	Weekday string
	Rows    []AvailabilityFormRow
}

type AvailabilityFormRow struct {
	Weekday string
	Start   string
	End     string
}

type Preview struct {
	Date   string
	Events []PreviewEvent
}

type PreviewEvent struct {
	Name  string
	Slots []string
	Error string
}

type ScheduledBooking struct {
	UID              string
	Customer         string
	Event            string
	Time             string
	Status           string
	StatusLabel      string
	Payment          string
	PaymentReference string
	HasPayment       bool
	DetailURL        string
	CancelAction     string
	ConfirmAction    string
	CanCancel        bool
	CanConfirm       bool
}

type BookingDetailPage struct {
	PageSlug            string
	UID                 string
	Event               string
	Time                string
	Location            string
	CustomerName        string
	CustomerEmail       string
	CustomerPhone       string
	Notes               string
	Guests              []BookingGuestDetail
	Status              string
	StatusLabel         string
	PaymentStatus       string
	PaymentStatusLabel  string
	HasPayment          bool
	PaymentExpiry       string
	PaymentReference    string
	ConfirmedBy         string
	ConfirmedAt         string
	PaymentInstructions string
	CreatedAt           string
	BackURL             string
	CancelAction        string
	ConfirmAction       string
	CanCancel           bool
	CanConfirm          bool
	ConfirmUnavailable  string
	PaymentEvents       []PaymentEventDetail
}

type PaymentEventDetail struct {
	CreatedAt string
	Type      string
	Message   string
	Actor     string
}

type BookingGuestDetail struct {
	Email  string
	Status string
}

type BookingPage struct {
	PageSlug            string
	PageName            string
	EventSlug           string
	Name                string
	Description         string
	Location            string
	Duration            string
	Timezone            string
	TimezoneCopy        string
	TrustCopy           string
	PolicyCopy          string
	NextCopy            string
	ContactCopy         string
	HostEmail           string
	Date                string
	SlotsURL            string
	BookURL             string
	Paid                bool
	Price               string
	PaymentInstructions string
	InviteeQuestion     string
	InviteeDefault      string
	SlotSelector        SlotSelector
	Calendar            BookingCalendar
	Error               string
}

type BookingCalendar struct {
	View                string
	MonthURL            string
	WeekURL             string
	PageURL             string
	BookURL             string
	EventName           string
	Duration            string
	Timezone            string
	Paid                bool
	PaymentInstructions string
	InviteeQuestion     string
	InviteeDefault      string
	Month               MonthCalendar
	Week                WeekCalendar
	Day                 SlotSelector
	Error               string
	CustomerName        string
	CustomerEmail       string
	CustomerPhone       string
	CustomerNotes       string
	GuestEmails         []string
}

type MonthCalendar struct {
	Title           string
	PreviousDate    string
	NextDate        string
	PreviousURL     string
	NextURL         string
	PreviousPartial string
	NextPartial     string
	Days            []CalendarDay
}

type WeekCalendar struct {
	Title           string
	PreviousDate    string
	NextDate        string
	PreviousURL     string
	NextURL         string
	PreviousPartial string
	NextPartial     string
	Days            []WeekDay
}

type CalendarDay struct {
	Date         string
	DayNumber    string
	Weekday      string
	URL          string
	PartialURL   string
	CurrentMonth bool
	Selected     bool
	Available    bool
}

type WeekDay struct {
	Date      string
	Weekday   string
	DayNumber string
	Slots     []SlotOption
	Error     string
}

type SlotSelector struct {
	Date  string
	Slots []SlotOption
	Error string
}

type SlotOption struct {
	StartAt  string
	Label    string
	EndLabel string
}

type BookingSuccess struct {
	UID                 string
	EventName           string
	PageName            string
	CustomerName        string
	Start               string
	End                 string
	Timezone            string
	Location            string
	Status              string
	StatusLabel         string
	PaymentStatus       string
	PaymentStatusLabel  string
	Paid                bool
	HasPayment          bool
	PaymentExpiry       string
	PaymentInstructions string
	ContextCopy         string
	PolicyCopy          string
	ContactCopy         string
	ManageURL           string
	BookAnotherURL      string
	CheckoutURL         string
	PendingPayment      bool
	HoldExpired         bool
}

type BookingCancelPage struct {
	UID                       string
	EventName                 string
	PageName                  string
	CustomerName              string
	Start                     string
	End                       string
	Timezone                  string
	Location                  string
	Status                    string
	StatusLabel               string
	PaymentStatus             string
	PaymentStatusLabel        string
	HasPayment                bool
	PaymentExpiry             string
	PaymentReference          string
	ContextCopy               string
	PolicyCopy                string
	ContactCopy               string
	PaymentReferenceURL       string
	CancelURL                 string
	RescheduleURL             string
	BookAnotherURL            string
	Cancelled                 bool
	CanManage                 bool
	CanSubmitPaymentReference bool
	HoldExpired               bool
}

type BookingReschedulePage struct {
	UID            string
	Token          string
	EventName      string
	PageName       string
	CustomerName   string
	CurrentStart   string
	CurrentEnd     string
	Timezone       string
	Location       string
	ContextCopy    string
	PolicyCopy     string
	ContactCopy    string
	Date           string
	DateURL        string
	RescheduleURL  string
	BookAnotherURL string
	Slots          []SlotOption
	Error          string
	Rescheduled    bool
}

type PublicErrorPage struct {
	Title          string
	Message        string
	BookAnotherURL string
}

type AdminUsersPage struct {
	Users   []auth.ManagedUser
	Pages   []auth.ManagedPage
	Message string
	Error   string
}

type AdminStatusPage struct {
	DatabaseStatus        string
	MigrationVersion      string
	MigrationStatus       string
	BuildInfo             string
	PublicURLStatus       string
	SecureCookiesStatus   string
	SMTPStatus            string
	EmailTestRecipient    string
	ProductionWarnings    []string
	EmailWorkerStatus     string
	EmailWorkerConfig     string
	EmailWorkerLastRun    string
	EmailWorkerFreshness  string
	PaidExpiryStatus      string
	PaidExpiryConfig      string
	PaidExpiryLastRun     string
	PaidExpiryFreshness   string
	ReadinessTitle        string
	ReadinessCopy         string
	Onboarding            []OnboardingChecklistItem
	EmailCountsAvailable  bool
	EmailPendingCount     string
	EmailRetryableCount   string
	EmailInProgressCount  string
	EmailFailedCount      string
	EmailStaleCount       string
	EmailOldestPending    string
	EmailOldestRetryable  string
	EmailOldestInProgress string
	EmailResults          []AdminEmailDeliveryResult
	EmailResultsNote      string
	PendingHoldsAvailable bool
	PendingHoldsCount     string
	CalendarFailureCount  string
	CalendarWarnings      []AdminCalendarWarning
	CalendarWarningsNote  string
	CalendarFailures      []AdminCalendarFailure
	CalendarFailuresNote  string
}

type AdminEmailDeliveryResult struct {
	Kind      string
	Recipient string
	Status    string
	When      string
	Error     string
}

type OnboardingChecklistItem struct {
	Label  string
	Detail string
	Status string
	Done   bool
	URL    string
}

type AdminCalendarFailure struct {
	HostUserUID string
	Name        string
	LastSync    string
	Result      string
}

type pageLister interface {
	ListPagesWithMembers() ([]auth.ManagedPage, error)
}

type AdminCalendarWarning struct {
	HostUserUID        string
	Name               string
	LastSuccessfulSync string
	LastFailedSync     string
	Warning            string
}

func BuildWorkspace(repo Repository, pageSlug string, date time.Time, now time.Time) (Workspace, error) {
	return BuildWorkspaceForHost(repo, pageSlug, date, now, "", CalendarSync{})
}

func BuildWorkspaceForHost(repo Repository, pageSlug string, date time.Time, now time.Time, hostUserUID string, calendarResult CalendarSync) (Workspace, error) {
	return BuildWorkspaceForHostView(repo, pageSlug, date, now, hostUserUID, calendarResult, "upcoming")
}

func BuildWorkspaceForHostView(repo Repository, pageSlug string, date time.Time, now time.Time, hostUserUID string, calendarResult CalendarSync, scheduledView string) (Workspace, error) {
	pageSlug = strings.TrimSpace(pageSlug)
	if pageSlug == "" {
		return Workspace{}, fmt.Errorf("page slug is required")
	}
	scheduledView = normalizeScheduledView(scheduledView)

	configs, err := repo.ListEventConfigsByPageSlug(pageSlug)
	if err != nil {
		return Workspace{}, fmt.Errorf("list page event configs: %w", err)
	}

	workspace := Workspace{
		PageSlug:      pageSlug,
		Date:          date.Format("2006-01-02"),
		EventCount:    fmt.Sprintf("%d", len(configs)),
		Events:        make([]EventCard, 0, len(configs)),
		PreviewURL:    "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/preview",
		ScheduledView: scheduledView,
	}
	workspace.applyScheduledNavigation(date)
	if strings.TrimSpace(hostUserUID) == "" && len(configs) > 0 {
		hostUserUID = configs[0].HostUserUID
	}
	workspace.Calendar = buildCalendarSync(repo, pageSlug, hostUserUID, calendarResult)
	for _, config := range configs {
		bookingPath := "/pages/" + url.PathEscape(pageSlug) + "/events/" + url.PathEscape(config.Slug)
		editPath := "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/events/" + url.PathEscape(config.Slug) + "/edit"
		workspace.Events = append(workspace.Events, EventCard{
			Name:        config.Name,
			Description: eventDescription(config),
			Slug:        config.Slug,
			Duration:    formatDuration(config.Duration),
			Timezone:    config.Timezone,
			BookingPath: bookingPath,
			PublicURL:   bookingPath,
			EditURL:     editPath,
		})
	}

	preview, err := BuildPreview(repo, pageSlug, configs, date, now)
	if err != nil {
		return Workspace{}, err
	}
	workspace.Preview = preview

	scheduledStart, scheduledEnd := scheduledRange(scheduledView, date, now)
	bookings, err := repo.ListBookingsForPage(pageSlug, scheduledStart, scheduledEnd)
	if err != nil {
		return Workspace{}, fmt.Errorf("list scheduled bookings: %w", err)
	}
	launchBookings, err := repo.ListBookingsForPage(pageSlug, now.AddDate(-1, 0, 0), now.AddDate(1, 0, 0))
	if err != nil {
		return Workspace{}, fmt.Errorf("list launch checklist bookings: %w", err)
	}
	workspace.Onboarding = BuildWorkspaceOnboardingChecklist(pageSlug, configs, workspace.Calendar.Sources, launchBookings)
	workspace.ReadinessTitle, workspace.ReadinessCopy = readinessSummary(workspace.Onboarding)
	eventConfigs := make(map[string]booking.EventConfig, len(configs))
	for _, config := range configs {
		eventConfigs[config.Slug] = config
	}
	workspace.Scheduled = make([]ScheduledBooking, 0, len(bookings))
	pendingHolds := make([]booking.Booking, 0)
	for _, b := range bookings {
		if b.Start.Before(scheduledStart) || !b.Start.Before(scheduledEnd) {
			continue
		}
		if isPendingPaymentHold(b) {
			pendingHolds = append(pendingHolds, b)
		}
		workspace.Scheduled = append(workspace.Scheduled, scheduledBookingView(pageSlug, eventConfigs, b))
	}
	sort.SliceStable(pendingHolds, func(i, j int) bool {
		return pendingHolds[i].ExpiresAt.Before(pendingHolds[j].ExpiresAt)
	})
	workspace.PendingHolds = make([]ScheduledBooking, 0, len(pendingHolds))
	for _, b := range pendingHolds {
		workspace.PendingHolds = append(workspace.PendingHolds, scheduledBookingView(pageSlug, eventConfigs, b))
	}

	return workspace, nil
}

func BuildWorkspaceOnboardingChecklist(pageSlug string, configs []booking.EventConfig, sources []CalendarSource, bookings []booking.Booking) []OnboardingChecklistItem {
	firstEventURL := "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/events/new"
	bookingURL := ""
	if len(configs) > 0 {
		bookingURL = "/pages/" + url.PathEscape(pageSlug) + "/events/" + url.PathEscape(configs[0].Slug)
	}

	paidEvents := false
	for _, config := range configs {
		paidEvents = paidEvents || config.Paid
	}
	bookingTested := hasConfirmedBooking(bookings)
	paidFlowTested := !paidEvents
	if paidEvents {
		for _, b := range bookings {
			if bookingHasPayment(b) && b.PaymentStatus == booking.PaymentStatusPaid {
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
		if source.Enabled && source.LastSuccessfulSync != "Never" && strings.TrimSpace(source.LastSuccessfulSync) != "" {
			calendarSynced = true
			break
		}
	}

	items := []OnboardingChecklistItem{
		checklistItem("First event created", "Create one real booking link with clear timezone, invitee instructions, and availability people can use.", len(configs) > 0, "Verified", firstEventURL),
		checklistItem("Signed-out test booking completed", "Open the public link from the event card and complete one booking as an invitee before sharing it.", bookingTested, "Verified", bookingURL),
	}
	if calendarUsed {
		items = append(items, checklistItem("Calendar sync verified", "Run sync for enabled iCal sources so external busy time blocks public slots.", calendarSynced, "Verified", "#calendar-sync"))
	} else {
		items = append(items, OnboardingChecklistItem{Label: "Calendar sync", Detail: "No enabled calendar sources saved. Add one only if external busy time should block slots.", Status: "Not needed", Done: true, URL: "#calendar-sync"})
	}
	if paidEvents {
		items = append(items, checklistItem("Paid flow rehearsed", "Book a paid event, submit a payment reference, and confirm the manual payment as an admin.", paidFlowTested, "Verified", bookingURL))
	} else {
		items = append(items, OnboardingChecklistItem{Label: "Paid flow", Detail: "No paid events exist yet.", Status: "Not needed", Done: true})
	}

	return items
}

func checklistItem(label, detail string, done bool, doneStatus, itemURL string) OnboardingChecklistItem {
	status := "Not ready"
	if done {
		status = doneStatus
	}
	return OnboardingChecklistItem{Label: label, Detail: detail, Status: status, Done: done, URL: itemURL}
}

func hasConfirmedBooking(bookings []booking.Booking) bool {
	for _, b := range bookings {
		if b.Status == booking.BookingStatusConfirmed {
			return true
		}
	}
	return false
}

func readinessSummary(items []OnboardingChecklistItem) (string, string) {
	for _, item := range items {
		if !item.Done {
			return "Not ready to share", "Finish the checklist before sending booking links to real invitees."
		}
	}
	return "Ready to share", "The required launch checks are complete for this workspace."
}

func scheduledBookingView(pageSlug string, eventConfigs map[string]booking.EventConfig, b booking.Booking) ScheduledBooking {
	config := eventConfigs[b.EventSlug]
	eventName := config.Name
	if eventName == "" {
		eventName = b.EventSlug
	}
	paymentExpiry := ""
	if isPendingPaymentHold(b) {
		paymentExpiry = "hold expires " + formatTime(b.ExpiresAt)
	}
	hasPayment := bookingHasPayment(b)
	payment := ""
	if hasPayment {
		payment = bookingPaymentLabel(b, paymentExpiry)
	}
	start, end := formatBookingTimes(b.Start, b.End, config.Timezone)
	return ScheduledBooking{
		UID:              b.UID,
		Customer:         b.CustomerName,
		Event:            eventName,
		Time:             start + "-" + end,
		Status:           b.Status,
		StatusLabel:      bookingStatusLabel(b),
		Payment:          payment,
		PaymentReference: strings.TrimSpace(b.PaymentReference),
		HasPayment:       hasPayment,
		DetailURL:        "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/bookings/" + url.PathEscape(b.UID),
		CancelAction:     "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/bookings/" + url.PathEscape(b.UID) + "/cancel",
		ConfirmAction:    "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/bookings/" + url.PathEscape(b.UID) + "/confirm-payment",
		CanCancel:        b.Status == booking.BookingStatusConfirmed || b.Status == booking.BookingStatusPending,
		CanConfirm:       b.Status == booking.BookingStatusPending && b.PaymentStatus == booking.PaymentStatusPending && strings.TrimSpace(b.PaymentProviderID) != "",
	}
}

func isPendingPaymentHold(b booking.Booking) bool {
	return b.Status == booking.BookingStatusPending && b.PaymentStatus == booking.PaymentStatusPending && !b.ExpiresAt.IsZero()
}

func (workspace *Workspace) applyScheduledNavigation(date time.Time) {
	base := "/app/pages/" + url.PathEscape(workspace.PageSlug) + "/workspace"
	dateText := date.Format("2006-01-02")
	workspace.ScheduledUpcoming = base + "?meetings=upcoming&date=" + url.QueryEscape(dateText)
	workspace.ScheduledWeekURL = base + "?meetings=week&date=" + url.QueryEscape(dateText)
	workspace.ScheduledMonthURL = base + "?meetings=month&date=" + url.QueryEscape(dateText)
	workspace.ScheduledEmpty = "No scheduled meetings in this view."
	switch workspace.ScheduledView {
	case "week":
		start := date.AddDate(0, 0, -daysSinceMonday(date))
		workspace.ScheduledTitle = start.Format("Jan 2") + " - " + start.AddDate(0, 0, 6).Format("Jan 2, 2006")
		workspace.ScheduledPrevURL = base + "?meetings=week&date=" + url.QueryEscape(start.AddDate(0, 0, -7).Format("2006-01-02"))
		workspace.ScheduledNextURL = base + "?meetings=week&date=" + url.QueryEscape(start.AddDate(0, 0, 7).Format("2006-01-02"))
		workspace.ScheduledEmpty = "No scheduled meetings this week."
	case "month":
		start := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, date.Location())
		workspace.ScheduledTitle = start.Format("January 2006")
		workspace.ScheduledPrevURL = base + "?meetings=month&date=" + url.QueryEscape(start.AddDate(0, -1, 0).Format("2006-01-02"))
		workspace.ScheduledNextURL = base + "?meetings=month&date=" + url.QueryEscape(start.AddDate(0, 1, 0).Format("2006-01-02"))
		workspace.ScheduledEmpty = "No scheduled meetings this month."
	default:
		workspace.ScheduledTitle = "Next 30 days"
		workspace.ScheduledPrevURL = ""
		workspace.ScheduledNextURL = ""
		workspace.ScheduledEmpty = "No scheduled meetings in the next 30 days."
	}
}

func scheduledRange(view string, date, now time.Time) (time.Time, time.Time) {
	switch normalizeScheduledView(view) {
	case "week":
		start := date.AddDate(0, 0, -daysSinceMonday(date))
		return start, start.AddDate(0, 0, 7)
	case "month":
		start := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, date.Location())
		return start, start.AddDate(0, 1, 0)
	default:
		return now, now.AddDate(0, 0, 30)
	}
}

func normalizeScheduledView(view string) string {
	switch strings.TrimSpace(view) {
	case "week", "month":
		return strings.TrimSpace(view)
	default:
		return "upcoming"
	}
}

func buildCalendarSync(repo Repository, pageSlug, hostUserUID string, result CalendarSync) CalendarSync {
	hostUserUID = fallbackString(strings.TrimSpace(hostUserUID), "system")
	sync := CalendarSync{
		HostUserUID: hostUserUID,
		SaveAction:  "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/calendar",
		SyncAction:  "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/calendar/sync",
		Message:     result.Message,
		Error:       result.Error,
	}

	sources, err := repo.ListCalendarSourcesForHost(hostUserUID)
	if err != nil {
		sync.Error = "Could not load calendar settings."
		return sync
	}
	sync.Sources = make([]CalendarSource, 0, len(sources))
	for _, source := range sources {
		if source.LastSuccessfulSyncAt.IsZero() && !calendarSyncResultFailed(source.LastSyncResult) {
			source.LastSuccessfulSyncAt = source.LastSyncAt
			source.LastSuccessfulSyncResult = source.LastSyncResult
		}
		if source.LastFailedSyncAt.IsZero() && calendarSyncResultFailed(source.LastSyncResult) {
			source.LastFailedSyncAt = source.LastSyncAt
			source.LastFailedSyncResult = source.LastSyncResult
		}
		view := CalendarSource{
			Name:               source.Name,
			URL:                source.URL,
			Enabled:            source.Enabled,
			Status:             calendarEnabledLabel(source.Enabled),
			LastSync:           formatCalendarLastSync(source.LastSyncAt, source.LastSyncResult),
			LastSuccessfulSync: formatCalendarLastSync(source.LastSuccessfulSyncAt, source.LastSuccessfulSyncResult),
			LastFailedSync:     formatCalendarLastSync(source.LastFailedSyncAt, source.LastFailedSyncResult),
			ImportedBusyCount:  fmt.Sprintf("%d", source.ImportedBusy),
			Warning:            calendarSourceWarning(source),
		}
		sync.Sources = append(sync.Sources, view)
		if sync.URL == "" && source.Name == defaultWorkspaceCalendarSourceName {
			sync.URL = source.URL
			sync.Enabled = source.Enabled
			sync.Status = view.Status
			sync.LastSync = view.LastSync
			sync.ImportedBusyCount = view.ImportedBusyCount
		}
	}
	if sync.URL != "" || sync.Status != "" {
		return sync
	}
	sync.Status = calendarEnabledLabel(false)
	sync.ImportedBusyCount = "0"

	return sync
}

func calendarEnabledLabel(enabled bool) string {
	if enabled {
		return "Enabled"
	}
	return "Disabled"
}

func calendarSourceWarning(source calendar.Source) string {
	if !source.Enabled {
		return ""
	}
	if source.LastSuccessfulSyncAt.IsZero() {
		if !source.LastFailedSyncAt.IsZero() {
			return "Warning: the last manual sync failed and this source has never synced successfully. Availability may be stale until sync succeeds."
		}
		return "Warning: this enabled source has never synced. Public availability will not include this calendar until you run Sync source."
	}
	if !source.LastFailedSyncAt.IsZero() && source.LastFailedSyncAt.After(source.LastSuccessfulSyncAt) {
		return "Warning: the last manual sync failed. Availability may be stale until sync succeeds."
	}
	if source.LastSuccessfulSyncAt.Before(time.Now().UTC().Add(-24 * time.Hour)) {
		return "Warning: the last successful sync is older than 24h. Availability may be stale until sync succeeds."
	}
	return ""
}

func calendarSyncResultFailed(result string) bool {
	result = strings.TrimSpace(result)
	return result != "" && !strings.HasPrefix(result, "Imported ")
}

func formatCalendarLastSync(lastSyncAt time.Time, result string) string {
	result = strings.TrimSpace(result)
	if lastSyncAt.IsZero() {
		if result == "" {
			return "Never synced"
		}
		return result
	}
	formatted := lastSyncAt.Format("2006-01-02 15:04")
	if result == "" {
		return formatted
	}
	return formatted + " - " + result
}

func BuildBookingDetail(repo Repository, pageSlug, uid string) (BookingDetailPage, error) {
	saved, err := repo.LoadBookingByUID(uid)
	if err != nil {
		return BookingDetailPage{}, err
	}
	if saved.PageSlug != pageSlug {
		return BookingDetailPage{}, fmt.Errorf("booking not found")
	}

	eventName := saved.EventSlug
	paymentInstructions := ""
	location := ""
	config, configErr := repo.LoadEventConfigByPageSlug(pageSlug, saved.EventSlug)
	if configErr == nil {
		if strings.TrimSpace(config.Name) != "" {
			eventName = config.Name
		}
		paymentInstructions = strings.TrimSpace(config.PaymentInstructions)
		location = strings.TrimSpace(config.Location)
	}
	pagePath := "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/bookings/" + url.PathEscape(saved.UID)
	guests := make([]BookingGuestDetail, 0, len(saved.Guests))
	for _, guest := range saved.Guests {
		guests = append(guests, BookingGuestDetail{Email: guest.Email, Status: guest.Status})
	}
	events, err := repo.LoadPaymentEventsForBooking(saved.UID)
	if err != nil {
		return BookingDetailPage{}, err
	}
	paymentEvents := make([]PaymentEventDetail, 0, len(events))
	for _, event := range events {
		paymentEvents = append(paymentEvents, PaymentEventDetail{
			CreatedAt: formatTime(event.CreatedAt),
			Type:      paymentEventLabel(event.Type),
			Message:   event.Message,
			Actor:     paymentEventActor(event),
		})
	}

	canConfirm := saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending && strings.TrimSpace(saved.PaymentProviderID) != ""
	confirmUnavailable := ""
	if !canConfirm && strings.TrimSpace(saved.PaymentProviderID) != "" {
		if saved.Status == booking.BookingStatusExpired {
			confirmUnavailable = "This payment hold expired, so the time is no longer reserved and cannot be manually confirmed. Ask the invitee to book another time."
		} else if saved.Status == booking.BookingStatusCancelled {
			confirmUnavailable = "This booking was cancelled, so manual payment confirmation is no longer available."
		}
	}

	hasPayment := bookingHasPayment(saved)
	start, end := formatBookingTimes(saved.Start, saved.End, config.Timezone)
	return BookingDetailPage{
		PageSlug:            pageSlug,
		UID:                 saved.UID,
		Event:               eventName,
		Time:                start + "-" + end,
		Location:            location,
		CustomerName:        saved.CustomerName,
		CustomerEmail:       saved.CustomerEmail,
		CustomerPhone:       fallbackString(strings.TrimSpace(saved.CustomerPhone), "-"),
		Notes:               fallbackString(strings.TrimSpace(saved.CustomerNotes), "-"),
		Guests:              guests,
		Status:              saved.Status,
		StatusLabel:         bookingStatusLabel(saved),
		PaymentStatus:       saved.PaymentStatus,
		PaymentStatusLabel:  paymentStatusLabel(saved),
		HasPayment:          hasPayment,
		PaymentExpiry:       paymentExpiryText(saved),
		PaymentReference:    fallbackString(strings.TrimSpace(saved.PaymentReference), "-"),
		ConfirmedBy:         fallbackString(strings.TrimSpace(saved.ConfirmedBy), "-"),
		ConfirmedAt:         formatOptionalTime(saved.ConfirmedAt),
		PaymentInstructions: paymentInstructions,
		CreatedAt:           formatTime(saved.CreatedAt),
		BackURL:             "/app/pages/" + url.PathEscape(pageSlug) + "/workspace",
		CancelAction:        pagePath + "/cancel",
		ConfirmAction:       pagePath + "/confirm-payment",
		CanCancel:           saved.Status == booking.BookingStatusConfirmed || saved.Status == booking.BookingStatusPending,
		CanConfirm:          canConfirm,
		ConfirmUnavailable:  confirmUnavailable,
		PaymentEvents:       paymentEvents,
	}, nil
}

func paymentEventLabel(eventType string) string {
	switch eventType {
	case booking.PaymentEventReferenceSubmitted:
		return "Reference submitted"
	case booking.PaymentEventConfirmAttempt:
		return "Confirm attempt"
	case booking.PaymentEventConfirmSuccess:
		return "Confirm success"
	case booking.PaymentEventConfirmFailure:
		return "Confirm failure"
	case booking.PaymentEventCancelPending:
		return "Pending hold cancelled"
	case booking.PaymentEventExpired:
		return "Hold expired"
	default:
		return eventType
	}
}

func bookingStatusLabel(saved booking.Booking) string {
	if saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending {
		return "Pending hold"
	}
	switch saved.Status {
	case booking.BookingStatusConfirmed:
		if saved.PaymentStatus == booking.PaymentStatusPaid {
			return "Confirmed and paid"
		}
		return "Confirmed"
	case booking.BookingStatusExpired:
		return "Expired"
	case booking.BookingStatusCancelled:
		return "Cancelled"
	case booking.BookingStatusPending:
		return "Pending"
	default:
		return saved.Status
	}
}

func paymentStatusLabel(saved booking.Booking) string {
	switch saved.PaymentStatus {
	case booking.PaymentStatusPending:
		if strings.TrimSpace(saved.PaymentReference) != "" {
			return "Reference submitted, waiting for host confirmation"
		}
		return "Waiting for host confirmation"
	case booking.PaymentStatusPaid:
		return "Confirmed/paid"
	case booking.PaymentStatusNone:
		return "No payment required"
	default:
		return saved.PaymentStatus
	}
}

func paymentEventActor(event booking.PaymentEvent) string {
	actorUID := strings.TrimSpace(event.ActorUID)
	actorEmail := strings.TrimSpace(event.ActorEmail)
	if actorUID == "" && actorEmail == "" {
		return "-"
	}
	if actorUID == "" {
		return actorEmail
	}
	if actorEmail == "" {
		return actorUID
	}
	return actorUID + " (" + actorEmail + ")"
}

func NewEventFormPage(pageSlug string, config booking.EventConfig, action string) EventFormPage {
	form := NewEventForm(config)
	if len(form.Availability) == 0 {
		form.Availability = defaultAvailabilityRows()
	}
	if form.Timezone == "" {
		form.Timezone = "Europe/Warsaw"
	}
	if form.DurationMinutes == "" {
		form.DurationMinutes = "30"
	}
	if form.SlotIntervalMinutes == "" {
		form.SlotIntervalMinutes = "30"
	}
	if form.MinNoticeMinutes == "" {
		form.MinNoticeMinutes = "0"
	}
	if form.MaxFutureMinutes == "" {
		form.MaxFutureMinutes = "43200"
	}
	form.AvailabilityDays = availabilityDays(form.Availability)
	title := "New event"
	if strings.TrimSpace(config.Slug) != "" {
		title = "Edit event"
	}

	return EventFormPage{PageSlug: pageSlug, Title: title, Action: action, Form: form, TimezoneOptions: commonTimezones(form.Timezone)}
}

func NewEventForm(config booking.EventConfig) EventForm {
	availability := make([]AvailabilityFormRow, 0, len(config.Availability))
	for _, rule := range config.Availability {
		availability = append(availability, AvailabilityFormRow{
			Weekday: rule.Weekday.String(),
			Start:   rule.Start,
			End:     rule.End,
		})
	}

	return EventForm{
		Slug:                config.Slug,
		HostUserUID:         config.HostUserUID,
		Name:                config.Name,
		Description:         config.Description,
		Location:            config.Location,
		InviteeQuestion:     config.InviteeQuestion,
		InviteeDefault:      config.InviteeQuestionDefault,
		Timezone:            config.Timezone,
		DurationMinutes:     minutesText(config.Duration),
		SlotIntervalMinutes: minutesText(config.SlotInterval),
		BufferBeforeMinutes: minutesText(config.BufferBefore),
		BufferAfterMinutes:  minutesText(config.BufferAfter),
		MinNoticeMinutes:    minutesText(config.MinNotice),
		MaxFutureMinutes:    minutesText(config.MaxFuture),
		Paid:                config.Paid,
		PriceCents:          intText(config.PriceCents),
		Currency:            config.Currency,
		PaymentTTLMinutes:   minutesText(config.PaymentTTL),
		PaymentInstructions: strings.TrimSpace(config.PaymentInstructions),
		Availability:        availability,
	}
}

func defaultAvailabilityRows() []AvailabilityFormRow {
	return []AvailabilityFormRow{
		{Weekday: time.Monday.String(), Start: "09:00", End: "17:00"},
		{Weekday: time.Tuesday.String(), Start: "09:00", End: "17:00"},
		{Weekday: time.Wednesday.String(), Start: "09:00", End: "17:00"},
		{Weekday: time.Thursday.String(), Start: "09:00", End: "17:00"},
		{Weekday: time.Friday.String(), Start: "09:00", End: "17:00"},
		{Weekday: time.Saturday.String()},
		{Weekday: time.Sunday.String()},
	}
}

func availabilityDays(rows []AvailabilityFormRow) []AvailabilityDay {
	days := []AvailabilityDay{
		{Weekday: time.Monday.String()},
		{Weekday: time.Tuesday.String()},
		{Weekday: time.Wednesday.String()},
		{Weekday: time.Thursday.String()},
		{Weekday: time.Friday.String()},
		{Weekday: time.Saturday.String()},
		{Weekday: time.Sunday.String()},
	}
	byDay := make(map[string][]AvailabilityFormRow)
	for _, row := range rows {
		weekday, err := parseFormWeekday(row.Weekday)
		if err != nil {
			byDay[row.Weekday] = append(byDay[row.Weekday], row)
			continue
		}
		row.Weekday = weekday.String()
		byDay[row.Weekday] = append(byDay[row.Weekday], row)
	}
	for i := range days {
		if rows := byDay[days[i].Weekday]; len(rows) > 0 {
			days[i].Rows = append(rows, AvailabilityFormRow{Weekday: days[i].Weekday})
			continue
		}
		days[i].Rows = []AvailabilityFormRow{{Weekday: days[i].Weekday}}
	}
	return days
}

func commonTimezones(selected string) []string {
	timezones := []string{
		"Europe/Warsaw",
		"UTC",
		"Europe/London",
		"Europe/Berlin",
		"Europe/Paris",
		"Europe/Madrid",
		"Europe/Rome",
		"America/New_York",
		"America/Chicago",
		"America/Denver",
		"America/Los_Angeles",
		"Asia/Tokyo",
		"Asia/Singapore",
		"Australia/Sydney",
	}
	selected = strings.TrimSpace(selected)
	for _, timezone := range timezones {
		if timezone == selected {
			return timezones
		}
	}
	if selected != "" {
		timezones = append([]string{selected}, timezones...)
	}
	return timezones
}

func BuildBookingPage(repo PublicRepository, pageSlug, eventSlug string, date time.Time, view string, now time.Time) (BookingPage, error) {
	config, err := repo.LoadEventConfigByPageSlug(pageSlug, eventSlug)
	if err != nil {
		return BookingPage{}, err
	}
	if view != "week" {
		view = "month"
	}
	pagePath := "/pages/" + url.PathEscape(config.PageSlug) + "/events/" + url.PathEscape(config.Slug)
	pageName := publicPageDisplayName(repo, config.PageSlug)
	hostEmail := publicHostEmail(repo, config.HostUserUID)

	page := BookingPage{
		PageSlug:            config.PageSlug,
		PageName:            pageName,
		EventSlug:           config.Slug,
		Name:                config.Name,
		Description:         eventDescription(config),
		Location:            strings.TrimSpace(config.Location),
		Duration:            formatDuration(config.Duration),
		Timezone:            config.Timezone,
		TimezoneCopy:        "All available times are shown in " + config.Timezone + ".",
		TrustCopy:           "Choose an available time for " + config.Name + ".",
		PolicyCopy:          "Use the manage link in your confirmation email to cancel or reschedule while the booking is active.",
		NextCopy:            "After you submit, you will see a confirmation page and receive the manage link by email.",
		ContactCopy:         publicContactCopy(hostEmail),
		HostEmail:           hostEmail,
		Date:                date.Format("2006-01-02"),
		SlotsURL:            pagePath + "/booking-slots",
		BookURL:             pagePath + "/book",
		Paid:                config.Paid,
		PaymentInstructions: strings.TrimSpace(config.PaymentInstructions),
		InviteeQuestion:     fallbackString(strings.TrimSpace(config.InviteeQuestion), "Additional info"),
		InviteeDefault:      strings.TrimSpace(config.InviteeQuestionDefault),
	}
	if config.Paid {
		page.Price = formatPrice(config.PriceCents, config.Currency)
		page.PolicyCopy = "Use the manage link in your confirmation email to cancel or reschedule while the booking is active. Paid bookings are held until the payment deadline and confirmed manually by the host."
	}

	selector, err := BuildSlotSelector(repo, config, date, now)
	if err != nil {
		page.SlotSelector = SlotSelector{Date: page.Date, Error: err.Error()}
		return page, nil
	}
	page.SlotSelector = selector
	calendar, err := BuildBookingCalendar(repo, config, date, view, now)
	if err != nil {
		page.Calendar = BookingCalendar{View: view, Day: SlotSelector{Date: page.Date, Error: err.Error()}}
		return page, nil
	}
	page.Calendar = calendar

	return page, nil
}

func publicPageDisplayName(repo PublicRepository, pageSlug string) string {
	if lister, ok := repo.(pageLister); ok {
		pages, err := lister.ListPagesWithMembers()
		if err == nil {
			for _, page := range pages {
				if page.Slug == pageSlug && strings.TrimSpace(page.Name) != "" {
					return strings.TrimSpace(page.Name)
				}
			}
		}
	}
	return fallbackString(humanizeSlug(pageSlug), pageSlug)
}

func publicHostEmail(repo PublicRepository, hostUserUID string) string {
	email, err := repo.LoadUserEmailByUID(hostUserUID)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(email)
}

func publicContactCopy(email string) string {
	if strings.TrimSpace(email) != "" {
		return "Questions? Contact " + strings.TrimSpace(email) + "."
	}
	return "Questions? Reply to your booking email or use the contact details the host shared with you."
}

func publicBookingContextCopy(eventName, pageName string) string {
	eventName = fallbackString(strings.TrimSpace(eventName), "this booking")
	pageName = strings.TrimSpace(pageName)
	if pageName == "" {
		return "This booking is for " + eventName + "."
	}
	return "This booking is for " + eventName + " with " + pageName + "."
}

func publicBookingPolicyCopy(hasPayment bool) string {
	if hasPayment {
		return "Use this page to manage the booking while it is active. Pending paid holds are only reserved until the payment deadline; confirmed payments are handled by the host."
	}
	return "Use this page to reschedule or cancel while the booking is active."
}

func humanizeSlug(slug string) string {
	parts := strings.Fields(strings.ReplaceAll(strings.TrimSpace(slug), "-", " "))
	for i, part := range parts {
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}

func BuildBookingCalendar(repo PublicRepository, config booking.EventConfig, date time.Time, view string, now time.Time) (BookingCalendar, error) {
	if view != "week" {
		view = "month"
	}
	pagePath := "/pages/" + url.PathEscape(config.PageSlug) + "/events/" + url.PathEscape(config.Slug)
	calendar := BookingCalendar{
		View:                view,
		MonthURL:            pagePath + "/calendar-month",
		WeekURL:             pagePath + "/calendar-week",
		PageURL:             pagePath,
		BookURL:             pagePath + "/book",
		EventName:           config.Name,
		Duration:            formatDuration(config.Duration),
		Timezone:            config.Timezone,
		Paid:                config.Paid,
		PaymentInstructions: strings.TrimSpace(config.PaymentInstructions),
		InviteeQuestion:     fallbackString(strings.TrimSpace(config.InviteeQuestion), "Additional info"),
		InviteeDefault:      strings.TrimSpace(config.InviteeQuestionDefault),
		CustomerNotes:       strings.TrimSpace(config.InviteeQuestionDefault),
	}
	day, err := BuildSlotSelector(repo, config, date, now)
	if err != nil {
		day = SlotSelector{Date: date.Format("2006-01-02"), Error: err.Error()}
	}
	calendar.Day = day
	if view == "week" {
		calendar.Week = buildWeekCalendar(repo, config, date, now, pagePath)
		return calendar, nil
	}
	calendar.Month = buildMonthCalendar(repo, config, date, now, pagePath)
	return calendar, nil
}

func buildMonthCalendar(repo PublicRepository, config booking.EventConfig, date time.Time, now time.Time, pagePath string) MonthCalendar {
	monthStart := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, date.Location())
	gridStart := monthStart.AddDate(0, 0, -daysSinceMonday(monthStart))
	busy, busyErr := loadBusyWindowsForDays(repo, config, gridStart, 42, now)
	previousDate := monthStart.AddDate(0, -1, 0).Format("2006-01-02")
	nextDate := monthStart.AddDate(0, 1, 0).Format("2006-01-02")
	month := MonthCalendar{
		Title:           monthStart.Format("January 2006"),
		PreviousDate:    previousDate,
		NextDate:        nextDate,
		PreviousURL:     pagePath + "?view=month&date=" + url.QueryEscape(previousDate),
		NextURL:         pagePath + "?view=month&date=" + url.QueryEscape(nextDate),
		PreviousPartial: pagePath + "/calendar-month?view=month&date=" + url.QueryEscape(previousDate),
		NextPartial:     pagePath + "/calendar-month?view=month&date=" + url.QueryEscape(nextDate),
		Days:            make([]CalendarDay, 0, 42),
	}
	for i := 0; i < 42; i++ {
		day := gridStart.AddDate(0, 0, i)
		selector, err := buildSlotSelectorWithBusy(config, day, now, busy)
		available := err == nil && len(selector.Slots) > 0
		if busyErr != nil {
			available = false
		}
		dateText := day.Format("2006-01-02")
		month.Days = append(month.Days, CalendarDay{
			Date:         dateText,
			DayNumber:    day.Format("2"),
			Weekday:      day.Format("Mon"),
			URL:          pagePath + "?view=month&date=" + url.QueryEscape(dateText),
			PartialURL:   pagePath + "/calendar-month?view=month&date=" + url.QueryEscape(dateText),
			CurrentMonth: day.Month() == monthStart.Month(),
			Selected:     sameDate(day, date),
			Available:    available,
		})
	}
	return month
}

func buildWeekCalendar(repo PublicRepository, config booking.EventConfig, date time.Time, now time.Time, pagePath string) WeekCalendar {
	weekStart := date.AddDate(0, 0, -daysSinceMonday(date))
	busy, busyErr := loadBusyWindowsForDays(repo, config, weekStart, 7, now)
	previousDate := weekStart.AddDate(0, 0, -7).Format("2006-01-02")
	nextDate := weekStart.AddDate(0, 0, 7).Format("2006-01-02")
	week := WeekCalendar{
		Title:           weekStart.Format("Jan 2") + " - " + weekStart.AddDate(0, 0, 6).Format("Jan 2, 2006"),
		PreviousDate:    previousDate,
		NextDate:        nextDate,
		PreviousURL:     pagePath + "?view=week&date=" + url.QueryEscape(previousDate),
		NextURL:         pagePath + "?view=week&date=" + url.QueryEscape(nextDate),
		PreviousPartial: pagePath + "/calendar-week?view=week&date=" + url.QueryEscape(previousDate),
		NextPartial:     pagePath + "/calendar-week?view=week&date=" + url.QueryEscape(nextDate),
		Days:            make([]WeekDay, 0, 7),
	}
	for i := 0; i < 7; i++ {
		day := weekStart.AddDate(0, 0, i)
		selector, err := buildSlotSelectorWithBusy(config, day, now, busy)
		weekDay := WeekDay{Date: day.Format("2006-01-02"), Weekday: day.Format("Mon"), DayNumber: day.Format("2")}
		if busyErr != nil {
			weekDay.Error = busyErr.Error()
		} else if err != nil {
			weekDay.Error = err.Error()
		} else {
			weekDay.Slots = selector.Slots
		}
		week.Days = append(week.Days, weekDay)
	}
	return week
}

func daysSinceMonday(date time.Time) int {
	return (int(date.Weekday()) + 6) % 7
}

func eventDescription(config booking.EventConfig) string {
	if description := strings.TrimSpace(config.Description); description != "" {
		return description
	}
	return "Choose a time that works for you."
}

func fallbackString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func sameDate(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func calendarDayClass(day CalendarDay) string {
	classes := []string{"month-day"}
	if !day.CurrentMonth {
		classes = append(classes, "outside-month")
	}
	if day.Selected {
		classes = append(classes, "selected-day")
	}
	if day.Available {
		classes = append(classes, "available-day")
	} else {
		classes = append(classes, "unavailable-day")
	}
	return strings.Join(classes, " ")
}

func bookingFlowData(calendar BookingCalendar) string {
	if calendar.Error != "" {
		return "bookingFlow(true)"
	}
	return "bookingFlow(false)"
}

func BuildSlotSelector(repo PublicRepository, config booking.EventConfig, date time.Time, now time.Time) (SlotSelector, error) {
	slotRequest, err := config.SlotRequest(date, now)
	if err != nil {
		return SlotSelector{}, err
	}

	dayStart := slotRequest.Date.In(slotRequest.Timezone)
	busy, err := repo.BusyWindowsForHost(config.HostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		return SlotSelector{}, fmt.Errorf("load busy windows: %w", err)
	}
	slotRequest.Busy = append(slotRequest.Busy, busy...)
	return buildSlotSelector(slotRequest, date)
}

func loadBusyWindowsForDays(repo PublicRepository, config booking.EventConfig, start time.Time, days int, now time.Time) ([]booking.TimeRange, error) {
	slotRequest, err := config.SlotRequest(start, now)
	if err != nil {
		return nil, err
	}

	rangeStart := slotRequest.Date.In(slotRequest.Timezone)
	busy, err := repo.BusyWindowsForHost(config.HostUserUID, rangeStart, rangeStart.AddDate(0, 0, days))
	if err != nil {
		return nil, fmt.Errorf("load busy windows: %w", err)
	}
	return busy, nil
}

func buildSlotSelectorWithBusy(config booking.EventConfig, date time.Time, now time.Time, busy []booking.TimeRange) (SlotSelector, error) {
	slotRequest, err := config.SlotRequest(date, now)
	if err != nil {
		return SlotSelector{}, err
	}

	dayStart := slotRequest.Date.In(slotRequest.Timezone)
	slotRequest.Busy = append(slotRequest.Busy, busyWindowsInRange(busy, dayStart, dayStart.AddDate(0, 0, 1))...)
	return buildSlotSelector(slotRequest, date)
}

func busyWindowsInRange(busy []booking.TimeRange, start, end time.Time) []booking.TimeRange {
	windows := make([]booking.TimeRange, 0, len(busy))
	for _, window := range busy {
		if window.Start.Before(end) && window.End.After(start) {
			windows = append(windows, window)
		}
	}
	return windows
}

func buildSlotSelector(slotRequest booking.SlotRequest, date time.Time) (SlotSelector, error) {
	slots, err := booking.GenerateSlots(slotRequest)
	if err != nil {
		return SlotSelector{}, err
	}

	selector := SlotSelector{Date: date.Format("2006-01-02"), Slots: make([]SlotOption, 0, len(slots))}
	for _, slot := range slots {
		selector.Slots = append(selector.Slots, SlotOption{
			StartAt:  slot.Start.Format(time.RFC3339),
			Label:    slot.Start.In(slotRequest.Timezone).Format("15:04"),
			EndLabel: slot.End.In(slotRequest.Timezone).Format("15:04"),
		})
	}

	return selector, nil
}

func NewBookingSuccess(saved booking.Booking, config booking.EventConfig) BookingSuccess {
	pendingPayment := saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending
	hasPayment := bookingHasPayment(saved)
	context := newPublicBookingContext(saved, config, "", "", hasPayment)
	start, end := formatBookingTimes(saved.Start, saved.End, config.Timezone)
	return BookingSuccess{
		UID:                 saved.UID,
		EventName:           context.EventName,
		PageName:            context.PageName,
		CustomerName:        saved.CustomerName,
		Start:               start,
		End:                 end,
		Timezone:            context.Timezone,
		Location:            context.Location,
		Status:              saved.Status,
		StatusLabel:         bookingStatusLabel(saved),
		PaymentStatus:       saved.PaymentStatus,
		PaymentStatusLabel:  paymentStatusLabel(saved),
		Paid:                hasPayment,
		HasPayment:          hasPayment,
		PaymentExpiry:       paymentExpiryText(saved),
		PaymentInstructions: strings.TrimSpace(config.PaymentInstructions),
		ContextCopy:         context.ContextCopy,
		PolicyCopy:          context.PolicyCopy,
		ContactCopy:         context.ContactCopy,
		ManageURL:           "/bookings/" + url.PathEscape(saved.UID) + "/manage?token=" + url.QueryEscape(saved.ManageToken),
		BookAnotherURL:      publicEventURL(saved.PageSlug, saved.EventSlug),
		PendingPayment:      pendingPayment,
		HoldExpired:         saved.Status == booking.BookingStatusExpired && saved.PaymentStatus == booking.PaymentStatusPending,
	}
}

func (success *BookingSuccess) ApplyPublicContext(saved booking.Booking, config booking.EventConfig, pageName, hostEmail string) {
	context := newPublicBookingContext(saved, config, pageName, hostEmail, success.HasPayment)
	success.EventName = context.EventName
	success.PageName = context.PageName
	success.Timezone = context.Timezone
	success.Location = context.Location
	success.ContextCopy = context.ContextCopy
	success.PolicyCopy = context.PolicyCopy
	success.ContactCopy = context.ContactCopy
	success.Start, success.End = formatBookingTimes(saved.Start, saved.End, config.Timezone)
}

func bookingPaymentLabel(saved booking.Booking, expiry string) string {
	status := paymentStatusLabel(saved)
	if expiry == "" {
		return status
	}
	return status + " (" + expiry + ")"
}

func bookingHasPayment(saved booking.Booking) bool {
	return saved.PaymentStatus != booking.PaymentStatusNone || strings.TrimSpace(saved.PaymentProviderID) != "" || !saved.ExpiresAt.IsZero() || strings.TrimSpace(saved.PaymentReference) != ""
}

func paymentExpiryText(saved booking.Booking) string {
	if saved.Status != booking.BookingStatusPending || saved.PaymentStatus != booking.PaymentStatusPending || saved.ExpiresAt.IsZero() {
		return ""
	}
	return formatTime(saved.ExpiresAt)
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

func NewBookingCancelPage(saved booking.Booking, token string, cancelled bool) BookingCancelPage {
	canManage := saved.Status == booking.BookingStatusConfirmed || saved.Status == booking.BookingStatusPending
	canSubmitPaymentReference := saved.Status == booking.BookingStatusPending && saved.PaymentStatus == booking.PaymentStatusPending && !saved.ExpiresAt.IsZero()
	hasPayment := bookingHasPayment(saved)
	context := newPublicBookingContext(saved, booking.EventConfig{}, "", "", hasPayment)
	return BookingCancelPage{
		UID:                       saved.UID,
		EventName:                 context.EventName,
		PageName:                  context.PageName,
		CustomerName:              saved.CustomerName,
		Start:                     saved.Start.Format("2006-01-02 15:04"),
		End:                       saved.End.Format("15:04"),
		Timezone:                  context.Timezone,
		Location:                  context.Location,
		Status:                    saved.Status,
		StatusLabel:               bookingStatusLabel(saved),
		PaymentStatus:             saved.PaymentStatus,
		PaymentStatusLabel:        paymentStatusLabel(saved),
		HasPayment:                hasPayment,
		PaymentExpiry:             paymentExpiryText(saved),
		PaymentReference:          strings.TrimSpace(saved.PaymentReference),
		ContextCopy:               context.ContextCopy,
		PolicyCopy:                context.PolicyCopy,
		ContactCopy:               context.ContactCopy,
		PaymentReferenceURL:       "/bookings/" + url.PathEscape(saved.UID) + "/payment-reference?token=" + url.QueryEscape(token),
		CancelURL:                 "/bookings/" + url.PathEscape(saved.UID) + "/cancel?token=" + url.QueryEscape(token),
		RescheduleURL:             "/bookings/" + url.PathEscape(saved.UID) + "/reschedule?token=" + url.QueryEscape(token),
		BookAnotherURL:            publicEventURL(saved.PageSlug, saved.EventSlug),
		Cancelled:                 cancelled,
		CanManage:                 canManage,
		CanSubmitPaymentReference: canSubmitPaymentReference,
		HoldExpired:               saved.Status == booking.BookingStatusExpired && saved.PaymentStatus == booking.PaymentStatusPending,
	}
}

func (page *BookingCancelPage) ApplyPublicContext(saved booking.Booking, config booking.EventConfig, pageName, hostEmail string) {
	context := newPublicBookingContext(saved, config, pageName, hostEmail, page.HasPayment)
	page.EventName = context.EventName
	page.PageName = context.PageName
	page.Timezone = context.Timezone
	page.Location = context.Location
	page.ContextCopy = context.ContextCopy
	page.PolicyCopy = context.PolicyCopy
	page.ContactCopy = context.ContactCopy
	page.Start, page.End = formatBookingTimes(saved.Start, saved.End, config.Timezone)
}

func NewBookingReschedulePage(saved booking.Booking, token string, config booking.EventConfig, date time.Time, slots []booking.Slot, err error, rescheduled bool) BookingReschedulePage {
	context := newPublicBookingContext(saved, config, "", "", bookingHasPayment(saved))
	currentStart, currentEnd := formatBookingTimes(saved.Start, saved.End, config.Timezone)
	location := time.UTC
	if loaded, loadErr := time.LoadLocation(config.Timezone); loadErr == nil {
		location = loaded
	}
	page := BookingReschedulePage{
		UID:            saved.UID,
		Token:          token,
		EventName:      context.EventName,
		PageName:       context.PageName,
		CustomerName:   saved.CustomerName,
		CurrentStart:   currentStart,
		CurrentEnd:     currentEnd,
		Timezone:       context.Timezone,
		Location:       context.Location,
		ContextCopy:    context.ContextCopy,
		PolicyCopy:     context.PolicyCopy,
		ContactCopy:    context.ContactCopy,
		Date:           date.In(location).Format("2006-01-02"),
		DateURL:        "/bookings/" + url.PathEscape(saved.UID) + "/reschedule",
		RescheduleURL:  "/bookings/" + url.PathEscape(saved.UID) + "/reschedule?token=" + url.QueryEscape(token),
		BookAnotherURL: publicEventURL(saved.PageSlug, saved.EventSlug),
		Slots:          make([]SlotOption, 0, len(slots)),
		Rescheduled:    rescheduled,
	}
	if err != nil {
		page.Error = err.Error()
		return page
	}
	for _, slot := range slots {
		page.Slots = append(page.Slots, SlotOption{
			StartAt:  slot.Start.Format(time.RFC3339),
			Label:    slot.Start.In(location).Format("15:04"),
			EndLabel: slot.End.In(location).Format("15:04"),
		})
	}
	return page
}

func (page *BookingReschedulePage) ApplyPublicContext(saved booking.Booking, config booking.EventConfig, pageName, hostEmail string) {
	context := newPublicBookingContext(saved, config, pageName, hostEmail, bookingHasPayment(saved))
	page.EventName = context.EventName
	page.PageName = context.PageName
	page.Timezone = context.Timezone
	page.Location = context.Location
	page.ContextCopy = context.ContextCopy
	page.PolicyCopy = context.PolicyCopy
	page.ContactCopy = context.ContactCopy
	page.CurrentStart, page.CurrentEnd = formatBookingTimes(saved.Start, saved.End, config.Timezone)
}

type publicBookingContext struct {
	EventName   string
	PageName    string
	Timezone    string
	Location    string
	ContextCopy string
	PolicyCopy  string
	ContactCopy string
}

func newPublicBookingContext(saved booking.Booking, config booking.EventConfig, pageName, hostEmail string, hasPayment bool) publicBookingContext {
	eventName := fallbackString(strings.TrimSpace(config.Name), strings.TrimSpace(saved.EventSlug))
	if eventName == "" {
		eventName = "this booking"
	}
	pageSlug := fallbackString(strings.TrimSpace(config.PageSlug), strings.TrimSpace(saved.PageSlug))
	pageName = fallbackString(strings.TrimSpace(pageName), fallbackString(humanizeSlug(pageSlug), pageSlug))
	timezone := strings.TrimSpace(config.Timezone)
	return publicBookingContext{
		EventName:   eventName,
		PageName:    pageName,
		Timezone:    timezone,
		Location:    strings.TrimSpace(config.Location),
		ContextCopy: publicBookingContextCopy(eventName, pageName),
		PolicyCopy:  publicBookingPolicyCopy(hasPayment),
		ContactCopy: publicContactCopy(hostEmail),
	}
}

func publicEventURL(pageSlug, eventSlug string) string {
	pageSlug = strings.TrimSpace(pageSlug)
	eventSlug = strings.TrimSpace(eventSlug)
	if pageSlug == "" || eventSlug == "" {
		return ""
	}
	return "/pages/" + url.PathEscape(pageSlug) + "/events/" + url.PathEscape(eventSlug)
}

func BuildPreview(repo Repository, pageSlug string, configs []booking.EventConfig, date time.Time, now time.Time) (Preview, error) {
	preview := Preview{Date: date.Format("2006-01-02"), Events: make([]PreviewEvent, 0, len(configs))}
	for _, config := range configs {
		event := PreviewEvent{Name: config.Name}
		slotRequest, err := config.SlotRequest(date, now)
		if err != nil {
			event.Error = err.Error()
			preview.Events = append(preview.Events, event)
			continue
		}

		dayStart := slotRequest.Date.In(slotRequest.Timezone)
		busy, err := repo.BusyWindowsForHost(config.HostUserUID, dayStart, dayStart.AddDate(0, 0, 1))
		if err != nil {
			return Preview{}, fmt.Errorf("load busy windows: %w", err)
		}
		slotRequest.Busy = append(slotRequest.Busy, busy...)

		slots, err := booking.GenerateSlots(slotRequest)
		if err != nil {
			event.Error = err.Error()
			preview.Events = append(preview.Events, event)
			continue
		}

		for _, slot := range firstSlots(slots, 8) {
			event.Slots = append(event.Slots, slot.Start.In(slotRequest.Timezone).Format("15:04"))
		}
		preview.Events = append(preview.Events, event)
	}

	return preview, nil
}

func firstSlots(slots []booking.Slot, limit int) []booking.Slot {
	if len(slots) <= limit {
		return slots
	}

	return slots[:limit]
}

func formatDuration(duration time.Duration) string {
	minutes := int(duration / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d hr", minutes/60)
	}

	return fmt.Sprintf("%d hr %d min", minutes/60, minutes%60)
}

func formatPrice(cents int, currency string) string {
	if cents <= 0 || strings.TrimSpace(currency) == "" {
		return "paid event"
	}

	return fmt.Sprintf("%d.%02d %s", cents/100, cents%100, strings.ToUpper(strings.TrimSpace(currency)))
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return "-"
	}

	return value.Format("2006-01-02 15:04")
}

func formatBookingTimes(start, end time.Time, timezone string) (string, string) {
	location := start.Location()
	if loaded, err := time.LoadLocation(strings.TrimSpace(timezone)); err == nil {
		location = loaded
	}
	return start.In(location).Format("2006-01-02 15:04"), end.In(location).Format("15:04")
}

func minutesText(duration time.Duration) string {
	if duration == 0 {
		return ""
	}

	return fmt.Sprintf("%d", int(duration/time.Minute))
}

func intText(value int) string {
	if value == 0 {
		return ""
	}

	return fmt.Sprintf("%d", value)
}

func adminUserRole(isAdmin bool) string {
	if isAdmin {
		return "admin"
	}
	return "user"
}
