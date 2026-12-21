package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/booking"
	"gomeet/internal/calendar"
	"gomeet/internal/email"
	"gomeet/internal/sqlite"

	_ "github.com/mattn/go-sqlite3"
)

func TestNewHandlerWiresBookingAPIToSQLite(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender, PublicURL: "https://meet.example.com"})
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if first.Code != http.StatusCreated {
		t.Fatalf("first status = %d, want %d, body %s", first.Code, http.StatusCreated, first.Body.String())
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if second.Code != http.StatusBadRequest {
		t.Fatalf("second status = %d, want %d, body %s", second.Code, http.StatusBadRequest, second.Body.String())
	}
}

func TestNewHandlerPassesHTTPSetupConfigToRouter(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandlerWithConfig(db, Config{HTTPSetupEnabled: true})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/setup", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /setup status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

func TestPendingPaidBookingExpiryStopsWhenContextIsCancelled(t *testing.T) {
	repo := &recordingPendingPaidBookingExpirer{calls: make(chan time.Time, 4)}
	ctx, cancel := context.WithCancel(context.Background())
	done := StartPendingPaidBookingExpiry(ctx, repo, 10*time.Millisecond)

	select {
	case now := <-repo.calls:
		if now.IsZero() {
			t.Fatalf("expiry time is zero")
		}
	case <-time.After(time.Second):
		t.Fatalf("expiry worker did not call repository")
	}

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("expiry worker did not stop after context cancellation")
	}
}

func TestSlotsAPIExcludesPersistedBookings(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}

	want := `{"slots":[{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestCancellationFreesSlotAndAllowsRebooking(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "workspace.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender, PublicURL: "https://meet.example.com"})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	manageURL := bookingManageURL(t, bookingResponse.Body.Bytes())
	cancelResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelResponse, httptest.NewRequest(http.MethodPost, manageURL, nil))
	if cancelResponse.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d, want %d, body %s", cancelResponse.Code, http.StatusNoContent, cancelResponse.Body.String())
	}
	if cancelResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cancel Cache-Control = %q, want no-store", cancelResponse.Header().Get("Cache-Control"))
	}

	rebookResponse := httptest.NewRecorder()
	handler.ServeHTTP(rebookResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if rebookResponse.Code != http.StatusCreated {
		t.Fatalf("rebook status = %d, want %d, body %s", rebookResponse.Code, http.StatusCreated, rebookResponse.Body.String())
	}
}

func TestAdminBookingListForceCancelAndRebook(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}
	uid := bookingUID(t, bookingResponse.Body.Bytes())

	listConfirmed := adminBookingList(t, db, handler)
	if listConfirmed.Bookings[0].UID != uid || listConfirmed.Bookings[0].Status != booking.BookingStatusConfirmed {
		t.Fatalf("listed booking = %#v, want uid %q confirmed", listConfirmed.Bookings[0], uid)
	}

	cancelRequest := httptest.NewRequest(http.MethodPost, "/admin/bookings/"+uid+"/cancel", nil)
	addAdminSession(t, db, cancelRequest)
	cancelResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelResponse, cancelRequest)
	if cancelResponse.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d, want %d, body %s", cancelResponse.Code, http.StatusNoContent, cancelResponse.Body.String())
	}

	listCancelled := adminBookingList(t, db, handler)
	if listCancelled.Bookings[0].UID != uid || listCancelled.Bookings[0].Status != booking.BookingStatusCancelled {
		t.Fatalf("listed booking = %#v, want uid %q cancelled", listCancelled.Bookings[0], uid)
	}

	rebookResponse := httptest.NewRecorder()
	handler.ServeHTTP(rebookResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(validBookingJSON("2027-01-04T09:00:00+01:00"))))
	if rebookResponse.Code != http.StatusCreated {
		t.Fatalf("rebook status = %d, want %d, body %s", rebookResponse.Code, http.StatusCreated, rebookResponse.Body.String())
	}
}

func TestPublicEventBookingExcludesBookedSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_phone": "+48123123123"
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}
	if slotsResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("slots Cache-Control = %q, want no-store", slotsResponse.Header().Get("Cache-Control"))
	}

	want := `{"slots":[{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestGuestDeclineFlowKeepsBookingConfirmedAndSlotBlocked(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(validPublicEventConfig()); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_phone": "+48123123123",
		"guest_emails": ["grace@example.com"]
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}
	uid := bookingUID(t, bookingResponse.Body.Bytes())
	processQueuedEmails(t, sender, repo, 3)
	declineURL := guestDeclineURL(t, sender.messages)

	confirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(confirmResponse, httptest.NewRequest(http.MethodGet, declineURL, nil))
	if confirmResponse.Code != http.StatusOK {
		t.Fatalf("confirm status = %d, want %d, body %s", confirmResponse.Code, http.StatusOK, confirmResponse.Body.String())
	}
	if !strings.Contains(confirmResponse.Body.String(), "Decline this invitation?") {
		t.Fatalf("confirm body = %s, want confirmation page", confirmResponse.Body.String())
	}
	loaded, err := repo.LoadBookingByUID(uid)
	if err != nil {
		t.Fatalf("LoadBookingByUID after GET returned error: %v", err)
	}
	if len(loaded.Guests) != 1 || loaded.Guests[0].Status != booking.BookingGuestStatusInvited {
		t.Fatalf("guests after GET = %#v, want invited", loaded.Guests)
	}

	declineResponse := httptest.NewRecorder()
	handler.ServeHTTP(declineResponse, httptest.NewRequest(http.MethodPost, declineURL, nil))
	if declineResponse.Code != http.StatusOK {
		t.Fatalf("decline status = %d, want %d, body %s", declineResponse.Code, http.StatusOK, declineResponse.Body.String())
	}
	loaded, err = repo.LoadBookingByUID(uid)
	if err != nil {
		t.Fatalf("LoadBookingByUID after POST returned error: %v", err)
	}
	if loaded.Status != booking.BookingStatusConfirmed {
		t.Fatalf("booking status = %q, want confirmed", loaded.Status)
	}
	if len(loaded.Guests) != 1 || loaded.Guests[0].Status != booking.BookingGuestStatusDeclined {
		t.Fatalf("guests after POST = %#v, want declined", loaded.Guests)
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}
	want := `{"slots":[{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestPublicEventSlotsExcludeSyncedCalendarBusyTime(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	putSource := httptest.NewRequest(http.MethodPut, "/admin/users/host_a/calendars/work", strings.NewReader(`{"enabled":true}`))
	addAdminSession(t, db, putSource)
	putRecorder := httptest.NewRecorder()
	handler.ServeHTTP(putRecorder, putSource)
	if putRecorder.Code != http.StatusOK {
		t.Fatalf("source status = %d, want %d, body %s", putRecorder.Code, http.StatusOK, putRecorder.Body.String())
	}

	syncBody := strings.NewReader(`{
		"source_name":"work",
		"from":"2027-01-04T00:00:00Z",
		"until":"2027-01-05T00:00:00Z",
		"ical":"BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:event-1\nDTSTART:20270104T080000Z\nDTEND:20270104T083000Z\nSUMMARY:Busy\nEND:VEVENT\nEND:VCALENDAR"
	}`)
	syncRequest := httptest.NewRequest(http.MethodPost, "/admin/users/host_a/calendars/sync", syncBody)
	addAdminSession(t, db, syncRequest)
	syncRecorder := httptest.NewRecorder()
	handler.ServeHTTP(syncRecorder, syncRequest)
	if syncRecorder.Code != http.StatusOK {
		t.Fatalf("sync status = %d, want %d, body %s", syncRecorder.Code, http.StatusOK, syncRecorder.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}

	want := `{"slots":[{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestPublicPageEventBookingExcludesBookedSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}

	want := `{"slots":[{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestConcurrentPublicPageEventBookingAllowsOnlyOneSameSlot(t *testing.T) {
	db := openFileSQLite(t)
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	startLine := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 10)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startLine
			body := strings.NewReader(`{
				"start_at": "2027-01-04T09:00:00+01:00",
				"customer_name": "Ada Lovelace",
				"customer_email": "ada` + string(rune('0'+i)) + `@example.com"
			}`)
			request := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body)
			request.RemoteAddr = "192.0.2." + strconv.Itoa(i+1) + ":1234"
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			responses <- response
		}()
	}

	close(startLine)
	wg.Wait()
	close(responses)

	created := 0
	rejected := 0
	for response := range responses {
		switch response.Code {
		case http.StatusCreated:
			created++
		case http.StatusConflict, http.StatusBadRequest:
			rejected++
		default:
			t.Fatalf("status = %d, want created/conflict/bad request, body %s", response.Code, response.Body.String())
		}
		if strings.Contains(strings.ToLower(response.Body.String()), "database is locked") {
			t.Fatalf("response contains database locked error: %s", response.Body.String())
		}
	}
	if created != 1 || rejected != 9 {
		t.Fatalf("created = %d, rejected = %d, want 1 created and 9 rejected", created, rejected)
	}

	bookings, err := repo.ListBookingsForPage("sales", time.Date(2027, time.January, 4, 0, 0, 0, 0, time.UTC), time.Date(2027, time.January, 5, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ListBookingsForPage returned error: %v", err)
	}
	if len(bookings) != 1 {
		t.Fatalf("saved bookings = %d, want 1", len(bookings))
	}
}

func TestNewHandlerPassesTrustedProxyCIDRsToRateLimiter(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandlerWithConfig(db, Config{TrustedProxyCIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	for i := 0; i < 5; i++ {
		request := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(`{}`))
		request.RemoteAddr = "10.0.0.2:1234"
		request.Header.Set("X-Forwarded-For", "198.51.100.1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code == http.StatusTooManyRequests {
			t.Fatalf("client one request %d was rate limited early", i+1)
		}
	}

	request := httptest.NewRequest(http.MethodPost, "/events/intro-call/bookings", strings.NewReader(`{}`))
	request.RemoteAddr = "10.0.0.2:1234"
	request.Header.Set("X-Forwarded-For", "198.51.100.2")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code == http.StatusTooManyRequests {
		t.Fatalf("second forwarded client incorrectly shared the first client's quota")
	}
}

func TestPublicURLPropagatesToBookingResponseAndEmails(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender, PublicURL: "https://meet.example.com/"})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"guest_emails": ["grace@example.com"]
	}`)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))
	if response.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", response.Code, http.StatusCreated, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `"manage_url":"https://meet.example.com/bookings/`) {
		t.Fatalf("booking body = %s, want absolute manage_url", response.Body.String())
	}

	processQueuedEmails(t, sender, repo, 3)
	if len(sender.messages) < 2 {
		t.Fatalf("sent messages = %d, want at least customer and guest messages", len(sender.messages))
	}
	if !messageBodyContains(sender.messages, "ada@example.com", "Manage booking: https://meet.example.com/bookings/") {
		t.Fatalf("customer manage URL missing public URL in messages: %#v", sender.messages)
	}
	if !messageBodyContains(sender.messages, "grace@example.com", "Decline this invitation: https://meet.example.com/bookings/") {
		t.Fatalf("guest decline URL missing public URL in messages: %#v", sender.messages)
	}
}

func TestExpiredPendingPublicPageEventBookingFreesSlotAndRejectsConfirm(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	start := time.Date(2027, time.January, 4, 9, 0, 0, 0, loc)
	end := start.Add(30 * time.Minute)
	pending := booking.Booking{
		UID:               "uid_expired",
		ManageToken:       "token_expired",
		PageSlug:          "sales",
		HostUserUID:       "host_a",
		EventSlug:         "intro-call",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_expired",
		CustomerName:      "Ada Lovelace",
		CustomerEmail:     "ada@example.com",
		CreatedAt:         time.Now().UTC().Add(-2 * time.Hour),
		Start:             start,
		End:               end,
		ExpiresAt:         time.Now().UTC().Add(-time.Hour),
	}
	if err := repo.SaveBooking(pending); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	rebookBody := strings.NewReader(`{
		"start_at": "` + start.Format(time.RFC3339) + `",
		"customer_name": "Grace Hopper",
		"customer_email": "grace@example.com"
	}`)
	rebookResponse := httptest.NewRecorder()
	handler.ServeHTTP(rebookResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", rebookBody))
	if rebookResponse.Code != http.StatusCreated {
		t.Fatalf("rebook status = %d, want %d, body %s", rebookResponse.Code, http.StatusCreated, rebookResponse.Body.String())
	}

	confirmRequest := httptest.NewRequest(http.MethodPost, "/payments/manual/manual_expired/confirm", nil)
	addAdminSession(t, db, confirmRequest)
	confirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(confirmResponse, confirmRequest)
	if confirmResponse.Code != http.StatusBadRequest {
		t.Fatalf("confirm status = %d, want %d, body %s", confirmResponse.Code, http.StatusBadRequest, confirmResponse.Body.String())
	}
	if !strings.Contains(confirmResponse.Body.String(), "booking payment hold expired") {
		t.Fatalf("confirm body = %s, want payment hold expired", confirmResponse.Body.String())
	}
}

func TestPublicPageEventCancellationFreesSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	cancelResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelResponse, httptest.NewRequest(http.MethodPost, bookingManageURL(t, bookingResponse.Body.Bytes()), nil))
	if cancelResponse.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d, want %d, body %s", cancelResponse.Code, http.StatusNoContent, cancelResponse.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}

	want := `{"slots":[{"start":"2027-01-04T09:00:00+01:00","end":"2027-01-04T09:30:00+01:00"},{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestPublicPageEventRescheduleMovesSlotPreservesFieldsAndRejectsTakenSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender, PublicURL: "https://meet.example.com"})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_notes": "Keep the notes",
		"guest_emails": ["grace@example.com"]
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	var created struct {
		Booking struct {
			UID         string `json:"uid"`
			CheckoutURL string `json:"checkout_url"`
			ManageURL   string `json:"manage_url"`
		} `json:"booking"`
	}
	if err := json.Unmarshal(bookingResponse.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode booking response: %v", err)
	}
	if created.Booking.UID == "" || created.Booking.CheckoutURL == "" || created.Booking.ManageURL == "" {
		t.Fatalf("booking response = %#v, want uid, checkout_url, and manage_url", created.Booking)
	}

	confirmRequest := httptest.NewRequest(http.MethodPost, created.Booking.CheckoutURL, nil)
	addAdminSession(t, db, confirmRequest)
	confirmRequest.Header.Set("Origin", "https://meet.example.com")
	confirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(confirmResponse, confirmRequest)
	if confirmResponse.Code != http.StatusOK {
		t.Fatalf("confirm status = %d, want %d, body %s", confirmResponse.Code, http.StatusOK, confirmResponse.Body.String())
	}
	confirmed, err := repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after confirm returned error: %v", err)
	}
	if confirmed.PaymentStatus != booking.PaymentStatusPaid || confirmed.PaymentProviderID == "" || confirmed.PaidAt.IsZero() {
		t.Fatalf("confirmed payment = %#v, want paid fields", confirmed)
	}

	managePage := httptest.NewRecorder()
	handler.ServeHTTP(managePage, httptest.NewRequest(http.MethodGet, created.Booking.ManageURL, nil))
	if managePage.Code != http.StatusOK {
		t.Fatalf("manage status = %d, want %d, body %s", managePage.Code, http.StatusOK, managePage.Body.String())
	}
	if !strings.Contains(managePage.Body.String(), "Reschedule") {
		t.Fatalf("manage body = %s, want reschedule link", managePage.Body.String())
	}

	rescheduleURL := strings.Replace(created.Booking.ManageURL, "/manage?", "/reschedule?", 1)
	reschedulePage := httptest.NewRecorder()
	handler.ServeHTTP(reschedulePage, httptest.NewRequest(http.MethodGet, rescheduleURL+"&date=2027-01-04", nil))
	if reschedulePage.Code != http.StatusOK {
		t.Fatalf("reschedule page status = %d, want %d, body %s", reschedulePage.Code, http.StatusOK, reschedulePage.Body.String())
	}
	if !strings.Contains(reschedulePage.Body.String(), "Choose a new time") || !strings.Contains(reschedulePage.Body.String(), "09:30") {
		t.Fatalf("reschedule page body missing available slot: %s", reschedulePage.Body.String())
	}

	form := url.Values{}
	form.Set("start_at", "2027-01-04T09:30:00+01:00")
	rescheduleRequest := httptest.NewRequest(http.MethodPost, rescheduleURL, strings.NewReader(form.Encode()))
	rescheduleRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rescheduleRequest.Header.Set("Origin", "https://meet.example.com")
	rescheduleResponse := httptest.NewRecorder()
	handler.ServeHTTP(rescheduleResponse, rescheduleRequest)
	if rescheduleResponse.Code != http.StatusSeeOther {
		t.Fatalf("reschedule status = %d, want %d, body %s", rescheduleResponse.Code, http.StatusSeeOther, rescheduleResponse.Body.String())
	}

	rescheduled, err := repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after reschedule returned error: %v", err)
	}
	if !rescheduled.Start.Equal(time.Date(2027, time.January, 4, 9, 30, 0, 0, time.FixedZone("", 60*60))) {
		t.Fatalf("rescheduled start = %v, want 2027-01-04 09:30 +0100", rescheduled.Start)
	}
	if rescheduled.CustomerNotes != "Keep the notes" || len(rescheduled.Guests) != 1 || rescheduled.Guests[0].Email != "grace@example.com" {
		t.Fatalf("rescheduled = %#v, want preserved notes and guest", rescheduled)
	}
	if rescheduled.PaymentStatus != booking.PaymentStatusPaid || rescheduled.PaymentProviderID != confirmed.PaymentProviderID || !rescheduled.PaidAt.Equal(confirmed.PaidAt) {
		t.Fatalf("rescheduled payment = %#v, want preserved paid fields from %#v", rescheduled, confirmed)
	}
	processQueuedEmails(t, sender, repo, 9)

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}
	wantSlots := `{"slots":[{"start":"2027-01-04T09:00:00+01:00","end":"2027-01-04T09:30:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != wantSlots {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), wantSlots)
	}

	takerBody := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Grace Hopper",
		"customer_email": "grace@example.com"
	}`)
	takerResponse := httptest.NewRecorder()
	handler.ServeHTTP(takerResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/bookings", takerBody))
	if takerResponse.Code != http.StatusCreated {
		t.Fatalf("taken-slot booking status = %d, want %d, body %s", takerResponse.Code, http.StatusCreated, takerResponse.Body.String())
	}

	takenForm := url.Values{}
	takenForm.Set("start_at", "2027-01-04T09:00:00+01:00")
	takenRequest := httptest.NewRequest(http.MethodPost, rescheduleURL, strings.NewReader(takenForm.Encode()))
	takenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	takenResponse := httptest.NewRecorder()
	handler.ServeHTTP(takenResponse, takenRequest)
	if takenResponse.Code != http.StatusBadRequest && takenResponse.Code != http.StatusConflict {
		t.Fatalf("taken reschedule status = %d, want bad request or conflict, body %s", takenResponse.Code, takenResponse.Body.String())
	}
	unchanged, err := repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after rejected reschedule returned error: %v", err)
	}
	if !unchanged.Start.Equal(rescheduled.Start) {
		t.Fatalf("booking moved to %v after rejected reschedule, want %v", unchanged.Start, rescheduled.Start)
	}

	if !messageBodyContains(sender.messages, "ada@example.com", "Starts: Mon, 04 Jan 2027 08:30:00 UTC") {
		t.Fatalf("customer reschedule notification missing new time: %#v", sender.messages)
	}
	if !messageBodyContains(sender.messages, "grace@example.com", "Starts: Mon, 04 Jan 2027 08:30:00 UTC") {
		t.Fatalf("guest reschedule notification missing new time: %#v", sender.messages)
	}
}

func TestPublicHTMLBookingCancellationFreesSlot(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	repo := sqlite.NewBookingRepository(db)
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}

	form := strings.NewReader("start_at=2027-01-04T09%3A00%3A00%2B01%3A00&customer_name=Ada+Lovelace&customer_email=ada%40example.com")
	bookRequest := httptest.NewRequest(http.MethodPost, "/pages/sales/events/intro-call/book", form)
	bookRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bookResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookResponse, bookRequest)
	if bookResponse.Code != http.StatusSeeOther {
		t.Fatalf("book status = %d, want %d, body %s", bookResponse.Code, http.StatusSeeOther, bookResponse.Body.String())
	}

	cancelURL := strings.Replace(bookResponse.Header().Get("Location"), "/success", "/cancel", 1)
	cancelRequest := httptest.NewRequest(http.MethodPost, cancelURL, strings.NewReader(""))
	cancelRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cancelResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelResponse, cancelRequest)
	if cancelResponse.Code != http.StatusSeeOther {
		t.Fatalf("cancel status = %d, want %d, body %s", cancelResponse.Code, http.StatusSeeOther, cancelResponse.Body.String())
	}
	if cancelResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cancel Cache-Control = %q, want no-store", cancelResponse.Header().Get("Cache-Control"))
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/pages/sales/events/intro-call/booking-slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}
	if slotsResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("slots Cache-Control = %q, want no-store", slotsResponse.Header().Get("Cache-Control"))
	}
	if !strings.Contains(slotsResponse.Body.String(), `value="2027-01-04T09:00:00+01:00"`) {
		t.Fatalf("slots partial does not show freed 09:00 slot: %s", slotsResponse.Body.String())
	}
}

func TestPaidPublicPageEventBookingLifecycle(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &switchableRecordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	repo := sqlite.NewBookingRepository(db)

	createEventRequest := httptest.NewRequest(http.MethodPut, "/admin/pages/sales/events/paid-call", strings.NewReader(paidPageEventJSON("paid-call", 15)))
	addAdminSession(t, db, createEventRequest)
	createEventResponse := httptest.NewRecorder()
	handler.ServeHTTP(createEventResponse, createEventRequest)
	if createEventResponse.Code != http.StatusOK {
		t.Fatalf("create paid event status = %d, want %d, body %s", createEventResponse.Code, http.StatusOK, createEventResponse.Body.String())
	}

	body := strings.NewReader(`{
		"start_at": "2027-01-04T09:00:00+01:00",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com"
	}`)
	bookingResponse := httptest.NewRecorder()
	handler.ServeHTTP(bookingResponse, httptest.NewRequest(http.MethodPost, "/pages/sales/events/paid-call/bookings", body))
	if bookingResponse.Code != http.StatusCreated {
		t.Fatalf("booking status = %d, want %d, body %s", bookingResponse.Code, http.StatusCreated, bookingResponse.Body.String())
	}

	var created struct {
		Booking struct {
			UID           string `json:"uid"`
			Status        string `json:"status"`
			PaymentStatus string `json:"payment_status"`
			CheckoutURL   string `json:"checkout_url"`
			ManageURL     string `json:"manage_url"`
		} `json:"booking"`
	}
	if err := json.Unmarshal(bookingResponse.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode booking response: %v", err)
	}
	if created.Booking.UID == "" || created.Booking.Status != booking.BookingStatusPending || created.Booking.PaymentStatus != booking.PaymentStatusPending || created.Booking.CheckoutURL == "" || created.Booking.ManageURL == "" {
		t.Fatalf("booking response = %#v, want pending payment with checkout_url", created.Booking)
	}
	assertPageSlotValue(t, handler, "/pages/sales/events/paid-call/booking-slots?date=2027-01-04", "2027-01-04T09:00:00+01:00", false)

	manageURL, err := url.Parse(created.Booking.ManageURL)
	if err != nil {
		t.Fatalf("parse manage URL: %v", err)
	}
	referencePath := strings.Replace(manageURL.RequestURI(), "/manage?", "/payment-reference?", 1)
	referenceForm := url.Values{"payment_reference": {" transfer ABC-123 "}}
	referenceRequest := httptest.NewRequest(http.MethodPost, referencePath, strings.NewReader(referenceForm.Encode()))
	referenceRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	referenceResponse := httptest.NewRecorder()
	handler.ServeHTTP(referenceResponse, referenceRequest)
	if referenceResponse.Code != http.StatusSeeOther {
		t.Fatalf("payment reference status = %d, want %d, body %s", referenceResponse.Code, http.StatusSeeOther, referenceResponse.Body.String())
	}
	referenced, err := repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after reference returned error: %v", err)
	}
	if referenced.PaymentReference != "transfer ABC-123" || referenced.Status != booking.BookingStatusPending || referenced.PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("referenced booking = %#v, want pending with trimmed reference", referenced)
	}
	duplicateReferenceForm := url.Values{"payment_reference": {"updated transfer DEF-456"}}
	duplicateReferenceRequest := httptest.NewRequest(http.MethodPost, referencePath, strings.NewReader(duplicateReferenceForm.Encode()))
	duplicateReferenceRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	duplicateReferenceResponse := httptest.NewRecorder()
	handler.ServeHTTP(duplicateReferenceResponse, duplicateReferenceRequest)
	if duplicateReferenceResponse.Code != http.StatusSeeOther {
		t.Fatalf("duplicate payment reference status = %d, want %d, body %s", duplicateReferenceResponse.Code, http.StatusSeeOther, duplicateReferenceResponse.Body.String())
	}
	referenced, err = repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after duplicate reference returned error: %v", err)
	}
	if referenced.PaymentReference != "updated transfer DEF-456" || referenced.Status != booking.BookingStatusPending || referenced.PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("duplicate referenced booking = %#v, want pending with updated reference", referenced)
	}
	processor := email.NewProcessor(sender, repo)
	processed, err := processor.Process(context.Background(), time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("Process queued pre-confirmation emails returned error: %v", err)
	}
	if processed != 4 {
		t.Fatalf("processed queued pre-confirmation emails = %d, want 4", processed)
	}

	unauthenticatedConfirm := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedConfirm, httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/"+created.Booking.UID+"/confirm-payment", nil))
	if unauthenticatedConfirm.Code != http.StatusUnauthorized && unauthenticatedConfirm.Code != http.StatusSeeOther {
		t.Fatalf("unauthenticated confirm status = %d, want unauthorized or login redirect", unauthenticatedConfirm.Code)
	}

	sender.fail = true
	confirmRequest := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/"+created.Booking.UID+"/confirm-payment", nil)
	addAdminSession(t, db, confirmRequest)
	confirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(confirmResponse, confirmRequest)
	if confirmResponse.Code != http.StatusSeeOther {
		t.Fatalf("admin confirm status = %d, want %d, body %s", confirmResponse.Code, http.StatusSeeOther, confirmResponse.Body.String())
	}
	confirmed, err := repo.LoadBookingByUID(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadBookingByUID after confirm returned error: %v", err)
	}
	if confirmed.Status != booking.BookingStatusConfirmed || confirmed.PaymentStatus != booking.PaymentStatusPaid || confirmed.PaidAt.IsZero() || confirmed.ConfirmedAt.IsZero() || confirmed.ConfirmedBy == "" {
		t.Fatalf("confirmed booking = %#v, want confirmed/paid with audit fields", confirmed)
	}
	processed, err = processor.Process(context.Background(), time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("Process failing confirmation emails returned error: %v", err)
	}
	if processed != 2 {
		t.Fatalf("processed failing confirmation emails = %d, want 2", processed)
	}
	deliveries := emailDeliveriesByKindAndStatus(t, db, created.Booking.UID)
	if deliveries[email.DeliveryBookingPendingPaid][email.DeliveryStatusSent] != 1 || deliveries[email.DeliveryHostPaidHold][email.DeliveryStatusSent] != 1 || deliveries[email.DeliveryHostPaymentReference][email.DeliveryStatusSent] != 2 {
		t.Fatalf("email deliveries = %#v, want sent pending paid, paid hold, and reference notifications", deliveries)
	}
	if deliveries[email.DeliveryBookingConfirmation][email.DeliveryStatusRetryable] != 1 || deliveries[email.DeliveryHostPaymentConfirmed][email.DeliveryStatusRetryable] != 1 {
		t.Fatalf("email deliveries = %#v, want queued retryable customer and host payment confirmations", deliveries)
	}

	sender.fail = false
	processed, err = processor.Process(context.Background(), time.Now().UTC().Add(2*time.Minute), 10)
	if err != nil {
		t.Fatalf("Process queued confirmation emails returned error: %v", err)
	}
	if processed != 2 {
		t.Fatalf("processed queued emails = %d, want 2", processed)
	}
	if !messageBodyContains(sender.messages, "ada@example.com", "Payment confirmed. Your booking is confirmed/paid.") {
		t.Fatalf("messages = %#v, want payment received confirmation", sender.messages)
	}
	deliveries = emailDeliveriesByKindAndStatus(t, db, created.Booking.UID)
	if deliveries[email.DeliveryBookingConfirmation][email.DeliveryStatusSent] != 1 || deliveries[email.DeliveryHostPaymentConfirmed][email.DeliveryStatusSent] != 1 {
		t.Fatalf("email deliveries = %#v, want processed confirmations marked sent", deliveries)
	}

	duplicateConfirmRequest := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/"+created.Booking.UID+"/confirm-payment", nil)
	addAdminSession(t, db, duplicateConfirmRequest)
	duplicateConfirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(duplicateConfirmResponse, duplicateConfirmRequest)
	if duplicateConfirmResponse.Code != http.StatusBadRequest || !strings.Contains(duplicateConfirmResponse.Body.String(), "booking cannot be confirmed manually") {
		t.Fatalf("duplicate confirm status/body = %d/%s, want rejected stale confirm", duplicateConfirmResponse.Code, duplicateConfirmResponse.Body.String())
	}
	events, err := repo.LoadPaymentEventsForBooking(created.Booking.UID)
	if err != nil {
		t.Fatalf("LoadPaymentEventsForBooking returned error: %v", err)
	}
	assertPaymentEventTypes(t, events, []string{
		booking.PaymentEventReferenceSubmitted,
		booking.PaymentEventReferenceSubmitted,
		booking.PaymentEventConfirmAttempt,
		booking.PaymentEventConfirmSuccess,
	})

	expiredConfig := validPublicEventConfig()
	expiredConfig.PageSlug = "sales"
	expiredConfig.HostUserUID = "host_a"
	expiredConfig.Slug = "expired-paid-call"
	expiredConfig.Name = "Expired Paid Call"
	expiredConfig.Paid = true
	expiredConfig.PriceCents = 5000
	expiredConfig.Currency = "PLN"
	expiredConfig.PaymentTTL = time.Minute
	if err := repo.SaveEventConfig(expiredConfig); err != nil {
		t.Fatalf("SaveEventConfig for expired paid event returned error: %v", err)
	}
	expiredStart := time.Date(2027, time.January, 4, 9, 30, 0, 0, time.FixedZone("CET", 60*60))
	expiredCreatedAt := time.Now().UTC().Add(-2 * time.Minute)
	if err := repo.SaveBooking(booking.Booking{
		UID:               "expired_paid_uid",
		ManageToken:       "expired_manage_token",
		PageSlug:          "sales",
		HostUserUID:       "host_a",
		EventSlug:         "expired-paid-call",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_expired_paid_uid",
		CustomerName:      "Grace Hopper",
		CustomerEmail:     "grace@example.com",
		Start:             expiredStart,
		End:               expiredStart.Add(30 * time.Minute),
		CreatedAt:         expiredCreatedAt,
		ExpiresAt:         expiredCreatedAt.Add(time.Minute),
	}); err != nil {
		t.Fatalf("SaveBooking for expired paid booking returned error: %v", err)
	}
	assertPageSlotValue(t, handler, "/pages/sales/events/expired-paid-call/booking-slots?date=2027-01-04", "2027-01-04T09:30:00+01:00", true)

	expiredReferencePath := "/bookings/expired_paid_uid/payment-reference?token=expired_manage_token"
	expiredReferenceRequest := httptest.NewRequest(http.MethodPost, expiredReferencePath, strings.NewReader(referenceForm.Encode()))
	expiredReferenceRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	expiredReferenceResponse := httptest.NewRecorder()
	handler.ServeHTTP(expiredReferenceResponse, expiredReferenceRequest)
	if expiredReferenceResponse.Code != http.StatusBadRequest || !strings.Contains(expiredReferenceResponse.Body.String(), "Payment hold expired") {
		t.Fatalf("expired reference status/body = %d/%s, want rejected", expiredReferenceResponse.Code, expiredReferenceResponse.Body.String())
	}

	expiredConfirmRequest := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/expired_paid_uid/confirm-payment", nil)
	addAdminSession(t, db, expiredConfirmRequest)
	expiredConfirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(expiredConfirmResponse, expiredConfirmRequest)
	if expiredConfirmResponse.Code != http.StatusBadRequest || !strings.Contains(expiredConfirmResponse.Body.String(), "booking payment hold expired") {
		t.Fatalf("expired confirm status/body = %d/%s, want rejected", expiredConfirmResponse.Code, expiredConfirmResponse.Body.String())
	}
	expired, err := repo.LoadBookingByUID("expired_paid_uid")
	if err != nil {
		t.Fatalf("LoadBookingByUID after expiry returned error: %v", err)
	}
	if expired.Status != booking.BookingStatusExpired || expired.PaymentStatus != booking.PaymentStatusPending {
		t.Fatalf("expired booking = %#v, want expired/pending", expired)
	}

	cancelledStart := time.Date(2027, time.January, 4, 10, 0, 0, 0, time.FixedZone("CET", 60*60))
	if err := repo.SaveBooking(booking.Booking{
		UID:               "cancelled_paid_uid",
		ManageToken:       "cancelled_manage_token",
		PageSlug:          "sales",
		HostUserUID:       "host_a",
		EventSlug:         "paid-call",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_cancelled_paid_uid",
		CustomerName:      "Katherine Johnson",
		CustomerEmail:     "katherine@example.com",
		Start:             cancelledStart,
		End:               cancelledStart.Add(15 * time.Minute),
		CreatedAt:         time.Now().UTC(),
		ExpiresAt:         time.Now().UTC().Add(30 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveBooking for cancelled paid booking returned error: %v", err)
	}
	cancelRequest := httptest.NewRequest(http.MethodPost, "/bookings/cancelled_paid_uid/cancel?token=cancelled_manage_token", nil)
	cancelResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelResponse, cancelRequest)
	if cancelResponse.Code != http.StatusSeeOther && cancelResponse.Code != http.StatusNoContent {
		t.Fatalf("cancel pending paid status = %d, want redirect or no content, body %s", cancelResponse.Code, cancelResponse.Body.String())
	}
	cancelledReferencePath := "/bookings/cancelled_paid_uid/payment-reference?token=cancelled_manage_token"
	cancelledReferenceRequest := httptest.NewRequest(http.MethodPost, cancelledReferencePath, strings.NewReader(referenceForm.Encode()))
	cancelledReferenceRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cancelledReferenceResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelledReferenceResponse, cancelledReferenceRequest)
	if cancelledReferenceResponse.Code != http.StatusBadRequest || !strings.Contains(cancelledReferenceResponse.Body.String(), "Payment hold cancelled") {
		t.Fatalf("cancelled reference status/body = %d/%s, want rejected", cancelledReferenceResponse.Code, cancelledReferenceResponse.Body.String())
	}
	cancelledConfirmRequest := httptest.NewRequest(http.MethodPost, "/app/pages/sales/workspace/bookings/cancelled_paid_uid/confirm-payment", nil)
	addAdminSession(t, db, cancelledConfirmRequest)
	cancelledConfirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(cancelledConfirmResponse, cancelledConfirmRequest)
	if cancelledConfirmResponse.Code != http.StatusBadRequest || !strings.Contains(cancelledConfirmResponse.Body.String(), "booking cannot be confirmed manually") {
		t.Fatalf("cancelled confirm status/body = %d/%s, want rejected", cancelledConfirmResponse.Code, cancelledConfirmResponse.Body.String())
	}
}

func TestManualPaymentConfirmQueuesFailedConfirmationEmail(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandlerWithConfig(db, Config{EmailSender: failingRecordingSender{}})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.Slug = "paid-call"
	config.Name = "Paid Call"
	config.Paid = true
	config.PriceCents = 5000
	config.Currency = "PLN"
	config.PaymentTTL = 15 * time.Minute
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}
	start := time.Now().UTC().Add(24 * time.Hour)
	if err := repo.SaveBooking(booking.Booking{
		UID:               "uid_1",
		ManageToken:       "manage_token",
		PageSlug:          "sales",
		EventSlug:         "paid-call",
		Status:            booking.BookingStatusPending,
		PaymentStatus:     booking.PaymentStatusPending,
		PaymentProviderID: "manual_123",
		CustomerName:      "Ada Lovelace",
		CustomerEmail:     "ada@example.com",
		Start:             start,
		End:               start.Add(30 * time.Minute),
		CreatedAt:         time.Now().UTC(),
		ExpiresAt:         time.Now().UTC().Add(15 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/payments/manual/manual_123/confirm", nil)
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("confirm status = %d, want %d, body %s", response.Code, http.StatusOK, response.Body.String())
	}
	deliveries, err := repo.ClaimPendingEmailDeliveries(time.Now().UTC().Add(2*time.Minute), 10)
	if err != nil {
		t.Fatalf("ClaimPendingEmailDeliveries returned error: %v", err)
	}
	queued := make(map[string]string, len(deliveries))
	for _, delivery := range deliveries {
		queued[delivery.Kind] = delivery.Recipient
	}
	if queued[email.DeliveryBookingConfirmation] != "ada@example.com" || queued[email.DeliveryHostPaymentConfirmed] == "" {
		t.Fatalf("queued deliveries = %#v, want customer confirmation and host payment-confirmed notifications", deliveries)
	}
}

func TestWorkspaceScheduledWeekAndMonthHideFreePayment(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	config := validPublicEventConfig()
	config.PageSlug = "sales"
	config.HostUserUID = "host_a"
	if err := repo.SaveEventConfig(config); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}
	start := time.Now().UTC().AddDate(0, 0, 7).Truncate(time.Minute)
	if err := repo.SaveBooking(booking.Booking{
		UID:           "free_uid",
		ManageToken:   "free_manage_token",
		PageSlug:      "sales",
		HostUserUID:   "host_a",
		EventSlug:     "intro-call",
		Status:        booking.BookingStatusConfirmed,
		PaymentStatus: booking.PaymentStatusNone,
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		Start:         start,
		End:           start.Add(30 * time.Minute),
		CreatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}

	for _, view := range []string{"week", "month"} {
		request := httptest.NewRequest(http.MethodGet, "/app/pages/sales/workspace?meetings="+view+"&date="+start.Format("2006-01-02"), nil)
		addAdminSession(t, db, request)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s workspace status = %d, body %s", view, response.Code, response.Body.String())
		}
		body := response.Body.String()
		for _, want := range []string{"Scheduled meetings", view, "Ada Lovelace", "Intro Call"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s workspace missing %q: %s", view, want, body)
			}
		}
		if strings.Contains(body, "payment:") || strings.Contains(body, "Payment status") {
			t.Fatalf("%s workspace shows free payment text: %s", view, body)
		}
	}
}

func TestAdminUsersPageManagesUsersAndWorkspaceMembers(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "admin-users.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	getRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, getRequest)
	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, getRequest)
	if getResponse.Code != http.StatusOK || !strings.Contains(getResponse.Body.String(), "Users &amp; workspaces") {
		t.Fatalf("admin users status/body = %d/%s", getResponse.Code, getResponse.Body.String())
	}

	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"create_user"}, "email": {"member@example.com"}, "name": {"Member"}, "password": {"change-me"}})
	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"create_user"}, "email": {"operator@example.com"}, "name": {"Operator"}, "password": {"change-me"}, "is_admin": {"1"}})
	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"save_page"}, "page_slug": {"support"}, "page_name": {"Support"}})
	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"add_member"}, "page_slug": {"support"}, "user_uid": {"member@example.com"}, "role": {"member"}})

	finalRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, finalRequest)
	finalResponse := httptest.NewRecorder()
	handler.ServeHTTP(finalResponse, finalRequest)
	if finalResponse.Code != http.StatusOK {
		t.Fatalf("final admin users status = %d, body %s", finalResponse.Code, finalResponse.Body.String())
	}
	body := finalResponse.Body.String()
	for _, want := range []string{"Team directory", "member@example.com", "operator@example.com", "Global administrator", "Support", "/support", "1 assigned user", "Role labels do not change permissions yet.", "Remove global access", "Remove user", "Remove access", "value=\"operator@example.com\"", "data-confirm-message=\"Remove member@example.com from Support?\""} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin users page missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "system@gomeet.local") {
		t.Fatalf("admin users page exposes internal system user: %s", body)
	}

	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"remove_member"}, "page_slug": {"support"}, "user_uid": {"member@example.com"}})
	removedRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, removedRequest)
	removedResponse := httptest.NewRecorder()
	handler.ServeHTTP(removedResponse, removedRequest)
	if removedResponse.Code != http.StatusOK {
		t.Fatalf("removed admin users status = %d, body %s", removedResponse.Code, removedResponse.Body.String())
	}
	if !strings.Contains(removedResponse.Body.String(), "No users are assigned.") {
		t.Fatalf("removed member body missing empty members state: %s", removedResponse.Body.String())
	}

	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"set_global_access"}, "user_uid": {"operator@example.com"}, "is_admin": {"0"}})
	demotedRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, demotedRequest)
	demotedResponse := httptest.NewRecorder()
	handler.ServeHTTP(demotedResponse, demotedRequest)
	if demotedResponse.Code != http.StatusOK || !strings.Contains(demotedResponse.Body.String(), "Grant global access") {
		t.Fatalf("demoted admin users status/body = %d/%s", demotedResponse.Code, demotedResponse.Body.String())
	}

	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"remove_user"}, "user_uid": {"member@example.com"}})
	userRemovedRequest := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, userRemovedRequest)
	userRemovedResponse := httptest.NewRecorder()
	handler.ServeHTTP(userRemovedResponse, userRemovedRequest)
	if userRemovedResponse.Code != http.StatusOK {
		t.Fatalf("removed user status = %d, body %s", userRemovedResponse.Code, userRemovedResponse.Body.String())
	}
	if strings.Contains(userRemovedResponse.Body.String(), "member@example.com") {
		t.Fatalf("removed user still appears: %s", userRemovedResponse.Body.String())
	}
}

func TestAdminUsersPageShowsWorkspaceIdentityAndEnablesLogin(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "workspace-identity.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO users (uid, email, name) VALUES ('alice', 'alice@gomeet.local', 'Alice')`); err != nil {
		t.Fatalf("insert Alice: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO pages (slug, name) VALUES ('acme', 'Acme')`); err != nil {
		t.Fatalf("insert Acme: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO page_members (page_id, user_id, role) SELECT pages.id, users.id, 'owner' FROM pages, users WHERE pages.slug = 'acme' AND users.uid = 'alice'`); err != nil {
		t.Fatalf("assign Alice to Acme: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	for _, want := range []string{"Alice", "alice@gomeet.local", "Acme", "Login unavailable", "Enable login"} {
		if !strings.Contains(response.Body.String(), want) {
			t.Fatalf("workspace identity page missing %q: %s", want, response.Body.String())
		}
	}

	postAdminForm(t, handler, db, "/admin/users", url.Values{"action": {"enable_login"}, "user_uid": {"alice"}, "password": {"change-me"}})
	repo := sqlite.NewBookingRepository(db)
	if _, err := repo.LoadLoginUserByEmail("alice@gomeet.local"); err != nil {
		t.Fatalf("Alice login was not enabled: %v", err)
	}
}

func TestAdminUsersPageRequiresAdminUser(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "admin-users-auth.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	repo := sqlite.NewBookingRepository(db)
	if _, err := repo.CreateLoginUser("member@example.com", "Member", "password-hash", false); err != nil {
		t.Fatalf("CreateLoginUser returned error: %v", err)
	}
	user, err := repo.LoadLoginUserByEmail("member@example.com")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	token := "member-session"
	if err := repo.CreateSession(auth.HashSessionToken(token), user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession returned error: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	request.AddCookie(&http.Cookie{Name: "gomeet_session", Value: token})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusForbidden, response.Body.String())
	}
}

func TestAdminStatusPageShowsDeploymentHealth(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "admin-status.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	handler, err := NewHandlerWithConfig(db, Config{
		PublicURL:                        "https://meet.example.com",
		SecureCookies:                    true,
		SMTPConfigured:                   true,
		Version:                          "test-build",
		EmailWorkerInterval:              30 * time.Second,
		EmailWorkerBatchSize:             10,
		EmailWorkerLastRun:               func() time.Time { return now.Add(time.Minute) },
		PendingPaidBookingExpiryInterval: time.Minute,
		PendingPaidBookingExpiryLastRun:  func() time.Time { return now.Add(2 * time.Minute) },
		CalendarSyncInterval:             15 * time.Minute,
		CalendarSyncLastRun:              func() time.Time { return now.Add(3 * time.Minute) },
	})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	if _, err := repo.EnqueueEmailDelivery("booking_1", "booking_confirmation", "ada@example.com", email.Message{To: []string{"ada@example.com"}, Subject: "hello"}, now); err != nil {
		t.Fatalf("EnqueueEmailDelivery returned error: %v", err)
	}
	event := validPublicEventConfig()
	event.PageSlug = "default"
	event.Paid = true
	event.PriceCents = 5000
	event.Currency = "PLN"
	event.PaymentTTL = 30 * time.Minute
	if err := repo.SaveEventConfig(event); err != nil {
		t.Fatalf("SaveEventConfig returned error: %v", err)
	}
	if err := repo.SaveBooking(booking.Booking{
		UID:               "booking_1",
		ManageToken:       "manage_1",
		PageSlug:          "default",
		HostUserUID:       "system",
		EventSlug:         "intro-call",
		Status:            booking.BookingStatusConfirmed,
		PaymentStatus:     booking.PaymentStatusPaid,
		PaymentProviderID: "manual_1",
		CustomerName:      "Ada Lovelace",
		CustomerEmail:     "ada@example.com",
		Start:             now.Add(24 * time.Hour),
		End:               now.Add(24*time.Hour + 30*time.Minute),
		CreatedAt:         now,
		PaidAt:            now,
	}); err != nil {
		t.Fatalf("SaveBooking returned error: %v", err)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "system", Name: "work", URL: "https://example.com/work.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource returned error: %v", err)
	}
	if _, err := repo.SaveCalendarSource(calendar.Source{HostUserUID: "system", Name: "personal", URL: "https://example.com/personal.ics", Enabled: true}); err != nil {
		t.Fatalf("SaveCalendarSource never-synced returned error: %v", err)
	}
	if err := repo.SaveCalendarSyncResult(calendar.Source{HostUserUID: "system", Name: "work", LastSyncAt: now, LastSyncResult: "fetch calendar: timeout"}); err != nil {
		t.Fatalf("SaveCalendarSyncResult returned error: %v", err)
	}
	if err := repo.RecordEmailDeliverySent("booking-confirmed", email.DeliveryBookingConfirmation, "ada@example.com", now); err != nil {
		t.Fatalf("RecordEmailDeliverySent returned error: %v", err)
	}
	if err := repo.RecordEmailDeliveryFailed("booking-cancelled", email.DeliveryBookingCancellation, "grace@example.com", "smtp rejected", now.Add(time.Minute)); err != nil {
		t.Fatalf("RecordEmailDeliveryFailed returned error: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	_, expected, err := repo.MigrationState()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Application setup incomplete", "Ready to share checklist", "Public URL configured", "Secure cookies configured", "SMTP verified", "First event created", "Signed-out test booking completed", "Calendar sync verified", "Paid flow rehearsed", "Verified", "Version", "test-build", "Database", "Connected", "Migrations", "Ready", fmt.Sprintf("%d of %d", expected, expected), "Configured", "Enabled", "SMTP", "Email worker", "30s, batch 10", "2026-01-01 12:01", "Freshness", "Paid expiry worker", "2026-01-01 12:02", "Calendar sync worker", "15m0s", "2026-01-01 12:03", "Email queue", "Pending", "In progress", "Oldest pending", "Stale in progress", "Email delivery", "Last success/failure", "booking_confirmation", "ada@example.com", "booking_cancellation", "grace@example.com", "smtp rejected", "Paid holds", "Sources needing attention", "automatic sync", "Last successful sync", "Last failed sync", "personal", "Never synced", "has never synced", "work", "Last sync failed", "Recent failures", "1 total failures", "fetch calendar: timeout"} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin status page missing %q: %s", want, body)
		}
	}
}

func TestAdminStatusPageShowsUnsafeProductionConfigWarnings(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "admin-status-warnings.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/admin/status", nil)
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, want := range []string{"Production warnings", "Unsafe configuration", "Missing public URL", "Secure cookies disabled", "SMTP missing"} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin status page missing %q: %s", want, body)
		}
	}
}

func TestAdminUsersPageShowsFriendlyDuplicateEmailError(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "admin-users-duplicate.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	form := url.Values{"action": {"create_user"}, "email": {"member@example.com"}, "name": {"Member"}, "password": {"change-me"}}
	postAdminForm(t, handler, db, "/admin/users", form)
	response := postAdminFormResponse(t, handler, db, "/admin/users", form)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusBadRequest, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "a user with this email already exists") {
		t.Fatalf("body missing duplicate error: %s", response.Body.String())
	}
}

func TestAdminEventConfigCanBeUsedByPublicEventSlots(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	handler, err := NewHandler(db)
	if err != nil {
		t.Fatalf("NewHandler returned error: %v", err)
	}

	adminBody := strings.NewReader(`{
		"event": {
			"name": "Intro Call",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 0,
			"max_future_minutes": 525600,
			"availability": [{"weekday":"Monday","start":"09:00","end":"10:00"}],
			"exceptions": []
		}
	}`)
	adminRequest := httptest.NewRequest(http.MethodPut, "/admin/events/intro-call", adminBody)
	addAdminSession(t, db, adminRequest)
	adminResponse := httptest.NewRecorder()
	handler.ServeHTTP(adminResponse, adminRequest)
	if adminResponse.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want %d, body %s", adminResponse.Code, http.StatusOK, adminResponse.Body.String())
	}

	slotsResponse := httptest.NewRecorder()
	handler.ServeHTTP(slotsResponse, httptest.NewRequest(http.MethodGet, "/events/intro-call/slots?date=2027-01-04", nil))
	if slotsResponse.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", slotsResponse.Code, http.StatusOK, slotsResponse.Body.String())
	}

	want := `{"slots":[{"start":"2027-01-04T09:00:00+01:00","end":"2027-01-04T09:30:00+01:00"},{"start":"2027-01-04T09:30:00+01:00","end":"2027-01-04T10:00:00+01:00"}]}` + "\n"
	if slotsResponse.Body.String() != want {
		t.Fatalf("slots body = %s, want %s", slotsResponse.Body.String(), want)
	}
}

func TestNewHandlerRejectsNilDatabase(t *testing.T) {
	_, err := NewHandler(nil)
	if err == nil {
		t.Fatalf("got nil error, want database is required")
	}
	if !strings.Contains(err.Error(), "database is required") {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), "database is required")
	}
}

func TestNewHandlerWithConfigUsesConfiguredEmailSender(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	sender := &recordingSender{}
	handler, err := NewHandlerWithConfig(db, Config{EmailSender: sender, SMTPConfigured: true})
	if err != nil {
		t.Fatalf("NewHandlerWithConfig returned error: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/admin/email/test", strings.NewReader(`{"to":"ada@example.com"}`))
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body %s", response.Code, http.StatusOK, response.Body.String())
	}
	if response.Body.String() != `{"status":"queued"}`+"\n" {
		t.Fatalf("body = %s, want queued status", response.Body.String())
	}
	if len(sender.messages) != 0 {
		t.Fatalf("sent messages before worker = %d, want 0", len(sender.messages))
	}
	repo := sqlite.NewBookingRepository(db)
	deliveries := emailDeliveriesByKindAndStatus(t, db, "")
	if deliveries[email.DeliveryTest][email.DeliveryStatusPending] != 1 {
		t.Fatalf("email deliveries = %#v, want one pending test email", deliveries)
	}
	processQueuedEmails(t, sender, repo, 1)
	if len(sender.messages) != 1 {
		t.Fatalf("sent messages = %d, want 1", len(sender.messages))
	}
	if sender.messages[0].To[0] != "ada@example.com" {
		t.Fatalf("recipient = %q, want %q", sender.messages[0].To[0], "ada@example.com")
	}
	deliveries = emailDeliveriesByKindAndStatus(t, db, "")
	if deliveries[email.DeliveryTest][email.DeliveryStatusSent] != 1 {
		t.Fatalf("email deliveries = %#v, want one sent test email", deliveries)
	}
}

type recordingSender struct {
	messages []email.Message
}

type switchableRecordingSender struct {
	fail     bool
	messages []email.Message
}

type failingRecordingSender struct{}

type recordingPendingPaidBookingExpirer struct {
	calls chan time.Time
}

func (r *recordingPendingPaidBookingExpirer) ExpirePendingPaidBookings(now time.Time) (int64, error) {
	r.calls <- now
	return 0, nil
}

func (s *recordingSender) Send(_ context.Context, msg email.Message) error {
	s.messages = append(s.messages, msg)
	return nil
}

func (s *switchableRecordingSender) Send(_ context.Context, msg email.Message) error {
	if s.fail {
		return fmt.Errorf("smtp unavailable")
	}
	s.messages = append(s.messages, msg)
	return nil
}

func (failingRecordingSender) Send(context.Context, email.Message) error {
	return fmt.Errorf("smtp unavailable")
}

func openFileSQLite(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "gomeet.db")+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(5)

	return db
}

func messageBodyContains(messages []email.Message, recipient, text string) bool {
	for _, msg := range messages {
		if len(msg.To) == 0 || msg.To[0] != recipient {
			continue
		}
		if strings.Contains(msg.TextBody, text) {
			return true
		}
	}

	return false
}

func processQueuedEmails(t *testing.T, sender email.Sender, repo email.QueueRepository, want int) {
	t.Helper()

	processed, err := email.NewProcessor(sender, repo).Process(context.Background(), time.Now().UTC(), 100)
	if err != nil {
		t.Fatalf("Process queued emails returned error: %v", err)
	}
	if processed != want {
		t.Fatalf("processed queued emails = %d, want %d", processed, want)
	}
}

func assertPaymentEventTypes(t *testing.T, events []booking.PaymentEvent, want []string) {
	t.Helper()
	if len(events) != len(want) {
		t.Fatalf("payment events = %#v, want types %v", events, want)
	}
	for i, event := range events {
		if event.Type != want[i] {
			t.Fatalf("payment event %d = %q, want %q; events = %#v", i, event.Type, want[i], events)
		}
	}
}

func emailDeliveriesByKindAndStatus(t *testing.T, db *sql.DB, bookingUID string) map[string]map[string]int {
	t.Helper()

	rows, err := db.Query(`SELECT kind, status, COUNT(*) FROM email_deliveries WHERE booking_uid = ? GROUP BY kind, status`, bookingUID)
	if err != nil {
		t.Fatalf("query email deliveries: %v", err)
	}
	defer rows.Close()

	deliveries := map[string]map[string]int{}
	for rows.Next() {
		var kind, status string
		var count int
		if err := rows.Scan(&kind, &status, &count); err != nil {
			t.Fatalf("scan email delivery count: %v", err)
		}
		if deliveries[kind] == nil {
			deliveries[kind] = map[string]int{}
		}
		deliveries[kind][status] = count
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate email delivery counts: %v", err)
	}

	return deliveries
}

func addAdminSession(t *testing.T, db *sql.DB, req *http.Request) {
	t.Helper()
	repo := sqlite.NewBookingRepository(db)
	count, err := repo.AdminCount()
	if err != nil {
		t.Fatalf("count admins: %v", err)
	}
	if count == 0 {
		hash, err := auth.HashPassword("secret")
		if err != nil {
			t.Fatalf("hash password: %v", err)
		}
		if _, err := repo.BootstrapAdmin("admin@example.com", "Admin", hash); err != nil {
			t.Fatalf("bootstrap admin: %v", err)
		}
	}
	user, err := repo.LoadLoginUserByEmail("admin@example.com")
	if err != nil {
		t.Fatalf("load admin: %v", err)
	}
	token := t.Name() + time.Now().Format(time.RFC3339Nano)
	if err := repo.CreateSession(auth.HashSessionToken(token), user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: "gomeet_session", Value: token})
	req.Header.Set("Origin", "http://"+req.Host)
}

func postAdminForm(t *testing.T, handler http.Handler, db *sql.DB, path string, form url.Values) {
	t.Helper()
	response := postAdminFormResponse(t, handler, db, path, form)
	if response.Code != http.StatusSeeOther {
		t.Fatalf("POST %s status = %d, want %d, body %s", path, response.Code, http.StatusSeeOther, response.Body.String())
	}
}

func postAdminFormResponse(t *testing.T, handler http.Handler, db *sql.DB, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func validBookingJSON(startAt string) string {
	return `{
		"start_at": "` + startAt + `",
		"customer_name": "Ada Lovelace",
		"customer_email": "ada@example.com",
		"customer_phone": "+48123123123"
	}`
}

func bookingManageURL(t *testing.T, body []byte) string {
	t.Helper()

	var response struct {
		Booking struct {
			ManageURL string `json:"manage_url"`
		} `json:"booking"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode booking response: %v", err)
	}
	if response.Booking.ManageURL == "" {
		t.Fatalf("manage_url is empty in %s", string(body))
	}

	return strings.Replace(response.Booking.ManageURL, "/manage?", "/cancel?", 1)
}

func bookingUID(t *testing.T, body []byte) string {
	t.Helper()

	var response struct {
		Booking struct {
			UID string `json:"uid"`
		} `json:"booking"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode booking response: %v", err)
	}
	if response.Booking.UID == "" {
		t.Fatalf("uid is empty in %s", string(body))
	}

	return response.Booking.UID
}

func guestDeclineURL(t *testing.T, messages []email.Message) string {
	t.Helper()

	for _, msg := range messages {
		if len(msg.To) == 0 || msg.To[0] != "grace@example.com" {
			continue
		}
		for _, line := range strings.Split(msg.TextBody, "\n") {
			const prefix = "Decline this invitation: "
			if strings.HasPrefix(line, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}
		}
	}

	t.Fatalf("guest decline URL not found in messages: %#v", messages)
	return ""
}

func adminBookingList(t *testing.T, db *sql.DB, handler http.Handler) struct {
	Bookings []struct {
		UID    string `json:"uid"`
		Status string `json:"status"`
	} `json:"bookings"`
} {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/admin/bookings?start=2027-01-04T08:00:00Z&end=2027-01-04T10:00:00Z", nil)
	addAdminSession(t, db, request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("admin list status = %d, want %d, body %s", response.Code, http.StatusOK, response.Body.String())
	}

	var decoded struct {
		Bookings []struct {
			UID    string `json:"uid"`
			Status string `json:"status"`
		} `json:"bookings"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode admin list response: %v", err)
	}
	if len(decoded.Bookings) == 0 {
		t.Fatalf("admin list returned no bookings")
	}

	return decoded
}

func validPublicEventConfig() booking.EventConfig {
	return booking.EventConfig{
		Slug:         "intro-call",
		Name:         "Intro Call",
		Timezone:     "Europe/Warsaw",
		Duration:     30 * time.Minute,
		SlotInterval: 30 * time.Minute,
		MaxFuture:    booking.MaxBookingHorizon,
		Availability: []booking.AvailabilityRule{{Weekday: time.Monday, Start: "09:00", End: "10:00"}},
	}
}

func paidPageEventJSON(slug string, paymentTTLMinutes int) string {
	return `{
		"event": {
			"slug": "` + slug + `",
			"host_user_uid": "host_a",
			"name": "Paid Call",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 0,
			"max_future_minutes": 525600,
			"paid": true,
			"price_cents": 5000,
			"currency": "PLN",
			"payment_ttl_minutes": ` + strconv.Itoa(paymentTTLMinutes) + `,
			"payment_instructions": "Pay by bank transfer after booking.",
			"availability": [{"weekday":"Monday","start":"09:00","end":"10:00"}],
			"exceptions": []
		}
	}`
}

func assertPageSlotValue(t *testing.T, handler http.Handler, path, value string, available bool) {
	t.Helper()

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("slots status = %d, want %d, body %s", response.Code, http.StatusOK, response.Body.String())
	}
	contains := strings.Contains(response.Body.String(), `value="`+value+`"`)
	if contains != available {
		t.Fatalf("slot %s availability = %t, want %t; body %s", value, contains, available, response.Body.String())
	}
}
