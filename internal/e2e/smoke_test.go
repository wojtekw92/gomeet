package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gomeet/internal/app"
	"gomeet/internal/sqlite"

	_ "github.com/mattn/go-sqlite3"
)

func TestPackage2HTTPSmoke(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gomeet-smoke.db")
	db, err := sql.Open("sqlite3", dbPath+"?_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open disposable sqlite database: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	handler, err := app.NewHandler(db)
	if err != nil {
		t.Fatalf("create app handler: %v", err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	postForm(t, client, server.URL, "/setup", url.Values{
		"email":    {"admin@example.com"},
		"name":     {"Admin"},
		"password": {"change-me"},
	}, http.StatusSeeOther)
	get(t, client, server.URL, "/app/pages/default/workspace", http.StatusOK)

	day := nextWeekday(time.Now().UTC().Add(24*time.Hour), time.Monday)
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatalf("load smoke timezone: %v", err)
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, loc)
	rescheduleStart := start.Add(30 * time.Minute)
	eventPath := "/pages/default/events/package-2-smoke"

	eventBody := fmt.Sprintf(`{
		"event": {
			"host_user_uid": "admin@example.com",
			"name": "Package 2 Smoke",
			"description": "Automated HTTP smoke event",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 0,
			"max_future_minutes": 43200,
			"availability": [{"weekday": %q, "start": "09:00", "end": "10:00"}],
			"exceptions": []
		}
	}`, start.Weekday().String())
	putJSON(t, client, server.URL, "/admin/pages/default/events/package-2-smoke", eventBody, http.StatusOK)
	get(t, client, server.URL, eventPath+"?date="+day.Format("2006-01-02"), http.StatusOK)

	assertSlotAvailable(t, client, server.URL, eventPath, day, start, true)
	booking := book(t, client, server.URL, eventPath, start)
	if booking.Booking.Status != "confirmed" || booking.Booking.PaymentStatus != "none" {
		t.Fatalf("booking status = %s/%s, want confirmed/none", booking.Booking.Status, booking.Booking.PaymentStatus)
	}
	if booking.Booking.ManageURL == "" {
		t.Fatalf("booking manage_url is empty")
	}
	assertSlotAvailable(t, client, server.URL, eventPath, day, start, false)

	manageURL := parseManageURL(t, booking.Booking.ManageURL)
	manageBody := get(t, client, server.URL, manageURL.RequestURI(), http.StatusOK)
	if !strings.Contains(manageBody, "Ada Smoke") || !strings.Contains(manageBody, "Reschedule") || !strings.Contains(manageBody, "Cancel this booking") {
		t.Fatalf("manage page missing booking controls: %s", manageBody)
	}

	postForm(t, client, server.URL, "/bookings/"+booking.Booking.UID+"/reschedule?token="+url.QueryEscape(manageURL.Query().Get("token")), url.Values{
		"start_at": {rescheduleStart.Format(time.RFC3339)},
	}, http.StatusSeeOther)
	assertSlotAvailable(t, client, server.URL, eventPath, day, start, true)
	assertSlotAvailable(t, client, server.URL, eventPath, day, rescheduleStart, false)

	postForm(t, client, server.URL, "/bookings/"+booking.Booking.UID+"/cancel?token="+url.QueryEscape(manageURL.Query().Get("token")), url.Values{}, http.StatusSeeOther)
	assertSlotAvailable(t, client, server.URL, eventPath, day, rescheduleStart, true)

	paidStart := start.Add(time.Hour)
	paidEventPath := "/pages/default/events/package-2-paid-smoke"
	paidEventBody := fmt.Sprintf(`{
		"event": {
			"host_user_uid": "admin@example.com",
			"name": "Package 2 Paid Smoke",
			"description": "Automated paid HTTP smoke event",
			"timezone": "Europe/Warsaw",
			"duration_minutes": 30,
			"slot_interval_minutes": 30,
			"buffer_before_minutes": 0,
			"buffer_after_minutes": 0,
			"min_notice_minutes": 0,
			"max_future_minutes": 43200,
			"paid": true,
			"price_cents": 2500,
			"currency": "PLN",
			"payment_ttl_minutes": 1,
			"payment_instructions": "Use transfer reference E2E-SMOKE.",
			"availability": [{"weekday": %q, "start": "10:00", "end": "11:00"}],
			"exceptions": []
		}
	}`, start.Weekday().String())
	putJSON(t, client, server.URL, "/admin/pages/default/events/package-2-paid-smoke", paidEventBody, http.StatusOK)
	paidBooking := book(t, client, server.URL, paidEventPath, paidStart)
	if paidBooking.Booking.Status != "pending" || paidBooking.Booking.PaymentStatus != "pending" {
		t.Fatalf("paid booking status = %s/%s, want pending/pending", paidBooking.Booking.Status, paidBooking.Booking.PaymentStatus)
	}
	assertSlotAvailable(t, client, server.URL, paidEventPath, day, paidStart, false)

	_, err = db.Exec(`UPDATE bookings SET expires_at = ? WHERE uid = ?`, time.Now().UTC().Add(-time.Minute).Format("2006-01-02T15:04:05.000000000Z07:00"), paidBooking.Booking.UID)
	if err != nil {
		t.Fatalf("force paid booking expiry time: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := app.StartPendingPaidBookingExpiry(ctx, sqlite.NewBookingRepository(db), 10*time.Millisecond)
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitFor(t, func() bool {
		body := get(t, client, server.URL, paidEventPath+"/slots?date="+day.Format("2006-01-02"), http.StatusOK)
		return strings.Contains(body, paidStart.Format(time.RFC3339))
	}, "paid hold slot to reopen after expiry worker")
}

func nextWeekday(start time.Time, weekday time.Weekday) time.Time {
	day := start
	for day.Weekday() != weekday {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

func get(t *testing.T, client *http.Client, baseURL, path string, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
	if err != nil {
		t.Fatalf("build GET %s: %v", path, err)
	}
	resp, body := do(t, client, req)
	if resp.StatusCode != wantStatus {
		t.Fatalf("GET %s status = %d, want %d, body %s", path, resp.StatusCode, wantStatus, body)
	}
	return body
}

func putJSON(t *testing.T, client *http.Client, baseURL, path, body string, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build PUT %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", baseURL)
	resp, responseBody := do(t, client, req)
	if resp.StatusCode != wantStatus {
		t.Fatalf("PUT %s status = %d, want %d, body %s", path, resp.StatusCode, wantStatus, responseBody)
	}
	return responseBody
}

func postForm(t *testing.T, client *http.Client, baseURL, path string, form url.Values, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("build form POST %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", baseURL)
	resp, body := do(t, client, req)
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s status = %d, want %d, body %s", path, resp.StatusCode, wantStatus, body)
	}
	return body
}

func postJSON(t *testing.T, client *http.Client, baseURL, path string, body []byte, wantStatus int) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build JSON POST %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, responseBody := do(t, client, req)
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s status = %d, want %d, body %s", path, resp.StatusCode, wantStatus, responseBody)
	}
	return responseBody
}

func do(t *testing.T, client *http.Client, req *http.Request) (*http.Response, string) {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.RequestURI(), err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", req.Method, req.URL.RequestURI(), err)
	}
	return resp, string(body)
}

func assertSlotAvailable(t *testing.T, client *http.Client, baseURL, eventPath string, day time.Time, start time.Time, available bool) {
	t.Helper()
	path := eventPath + "/slots?date=" + day.Format("2006-01-02")
	body := get(t, client, baseURL, path, http.StatusOK)
	var response struct {
		Slots []struct {
			Start string `json:"start"`
		} `json:"slots"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("decode slots response: %v", err)
	}
	for _, slot := range response.Slots {
		if slot.Start == start.Format(time.RFC3339) {
			if !available {
				t.Fatalf("slot %s is available, want blocked", start.Format(time.RFC3339))
			}
			return
		}
	}
	if available {
		t.Fatalf("slot %s is blocked, want available; slots = %#v", start.Format(time.RFC3339), response.Slots)
	}
}

func waitFor(t *testing.T, check func() bool, description string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func book(t *testing.T, client *http.Client, baseURL, eventPath string, start time.Time) bookingResponse {
	t.Helper()
	body := []byte(fmt.Sprintf(`{
		"start_at": %q,
		"customer_name": "Ada Smoke",
		"customer_email": "ada-smoke@example.com",
		"customer_phone": "+48123123123",
		"customer_notes": "Package 2 smoke booking",
		"guest_emails": ["guest-smoke@example.com"]
	}`, start.Format(time.RFC3339)))
	responseBody := postJSON(t, client, baseURL, eventPath+"/bookings", body, http.StatusCreated)
	var response bookingResponse
	if err := json.Unmarshal([]byte(responseBody), &response); err != nil {
		t.Fatalf("decode booking response: %v", err)
	}
	return response
}

func parseManageURL(t *testing.T, rawURL string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse manage_url %q: %v", rawURL, err)
	}
	if parsed.Path == "" || parsed.Query().Get("token") == "" {
		t.Fatalf("manage_url %q missing path or token", rawURL)
	}
	return parsed
}

type bookingResponse struct {
	Booking struct {
		UID           string `json:"uid"`
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
		ManageURL     string `json:"manage_url"`
	} `json:"booking"`
}
