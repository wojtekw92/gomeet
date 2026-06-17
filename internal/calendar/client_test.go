package calendar

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestICalFetcherFetchesCalendar(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\nEND:VCALENDAR\n"))
	}))
	t.Cleanup(server.Close)

	fetcher := ICalFetcher{Client: server.Client(), MaxBytes: 1024, AllowHTTP: true, AllowPrivateHosts: true}
	data, err := fetcher.Fetch(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Fetch returned error: %v", err)
	}
	if string(data) != "BEGIN:VCALENDAR\nEND:VCALENDAR\n" {
		t.Fatalf("data = %q", data)
	}
}

func TestICalFetcherRejectsHTTPWithoutOverride(t *testing.T) {
	fetcher := ICalFetcher{AllowHTTP: false}
	_, err := fetcher.Fetch(context.Background(), "http://example.test/calendar.ics")
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "unsupported URL scheme") {
		t.Fatalf("error = %v", err)
	}
}

func TestICalFetcherLimitsResponseSize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("123456"))
	}))
	t.Cleanup(server.Close)

	fetcher := ICalFetcher{Client: server.Client(), MaxBytes: 5, AllowHTTP: true, AllowPrivateHosts: true}
	_, err := fetcher.Fetch(context.Background(), server.URL)
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Fatalf("error = %v", err)
	}
}

func TestCalDAVFetcherReportsCalendarData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "REPORT" {
			t.Fatalf("method = %s, want REPORT", r.Method)
		}
		if r.Header.Get("Depth") != "1" {
			t.Fatalf("Depth = %q, want 1", r.Header.Get("Depth"))
		}
		username, password, ok := r.BasicAuth()
		if !ok || username != "alice" || password != "secret" {
			t.Fatalf("BasicAuth = %q/%q/%v", username, password, ok)
		}

		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:propstat>
      <d:prop><c:calendar-data>BEGIN:VCALENDAR
BEGIN:VEVENT
UID:one
END:VEVENT
END:VCALENDAR</c:calendar-data></d:prop>
    </d:propstat>
  </d:response>
</d:multistatus>`))
	}))
	t.Cleanup(server.Close)

	fetcher := CalDAVFetcher{Client: server.Client(), MaxBytes: 4096, AllowHTTP: true, AllowPrivateHosts: true}
	data, err := fetcher.Fetch(context.Background(), server.URL, "alice", "secret")
	if err != nil {
		t.Fatalf("Fetch returned error: %v", err)
	}
	if !strings.Contains(string(data), "UID:one") {
		t.Fatalf("data = %q", data)
	}
}

func TestSourceClientFallsBackFromCalDAVToICal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "REPORT":
			http.Error(w, "caldav failed", http.StatusInternalServerError)
		case http.MethodGet:
			_, _ = w.Write([]byte("BEGIN:VCALENDAR\nEND:VCALENDAR\n"))
		default:
			t.Fatalf("method = %s", r.Method)
		}
	}))
	t.Cleanup(server.Close)

	client := SourceClient{
		ICal:   ICalFetcher{Client: server.Client(), MaxBytes: 1024, AllowHTTP: true, AllowPrivateHosts: true},
		CalDAV: CalDAVFetcher{Client: server.Client(), MaxBytes: 1024, AllowHTTP: true, AllowPrivateHosts: true},
	}
	data, err := client.FetchCalendar(context.Background(), Source{
		Kind:            SourceKindCalDAV,
		CalDAVURL:       server.URL,
		FallbackICalURL: server.URL,
	})
	if err != nil {
		t.Fatalf("FetchCalendar returned error: %v", err)
	}
	if string(data) != "BEGIN:VCALENDAR\nEND:VCALENDAR\n" {
		t.Fatalf("data = %q", data)
	}
}

func TestICalFetcherRejectsLocalhost(t *testing.T) {
	fetcher := ICalFetcher{}
	_, err := fetcher.Fetch(context.Background(), "https://localhost/calendar.ics")
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("error = %v", err)
	}
}

func TestICalFetcherRejectsPrivateIP(t *testing.T) {
	tests := []string{
		"https://127.0.0.1/calendar.ics",
		"https://[::1]/calendar.ics",
		"https://[fc00::1]/calendar.ics",
		"https://[fe80::1]/calendar.ics",
		"https://169.254.169.254/latest/meta-data/",
	}

	for _, rawURL := range tests {
		t.Run(rawURL, func(t *testing.T) {
			fetcher := ICalFetcher{}
			_, err := fetcher.Fetch(context.Background(), rawURL)
			if err == nil {
				t.Fatal("Fetch returned nil error")
			}
			if !strings.Contains(err.Error(), "not allowed") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestICalFetcherRejectsPrivateRedirect(t *testing.T) {
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusFound,
			Status:     "302 Found",
			Header:     http.Header{"Location": []string{"https://127.0.0.1/calendar.ics"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	fetcher := ICalFetcher{Client: &http.Client{Transport: transport}}

	_, err := fetcher.Fetch(context.Background(), "https://93.184.216.34/calendar.ics")
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("error = %v", err)
	}
}

func TestICalFetcherRejectsRedirectChainToPrivateHost(t *testing.T) {
	requests := 0
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		location := "https://93.184.216.34/next.ics"
		if strings.Contains(req.URL.Path, "next") {
			location = "https://169.254.169.254/latest/meta-data/"
		}
		return &http.Response{
			StatusCode: http.StatusFound,
			Status:     "302 Found",
			Header:     http.Header{"Location": []string{location}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})
	fetcher := ICalFetcher{Client: &http.Client{Transport: transport}}

	_, err := fetcher.Fetch(context.Background(), "https://93.184.216.34/calendar.ics")
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("error = %v", err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want 2", requests)
	}
}

func TestICalFetcherRejectsPrivateDialTargetAfterRebinding(t *testing.T) {
	oldLookupIPAddr := calendarLookupIPAddr
	lookupCalls := 0
	calendarLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		lookupCalls++
		if host != "rebind.test" {
			return nil, fmt.Errorf("unexpected host %q", host)
		}
		if lookupCalls == 1 {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	t.Cleanup(func() { calendarLookupIPAddr = oldLookupIPAddr })

	dialed := false
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, fmt.Errorf("dial should not be called")
	}}
	fetcher := ICalFetcher{Client: &http.Client{Transport: transport}, AllowHTTP: true}

	_, err := fetcher.Fetch(context.Background(), "http://rebind.test/calendar.ics")
	if err == nil {
		t.Fatal("Fetch returned nil error")
	}
	if !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("error = %v", err)
	}
	if dialed {
		t.Fatal("dialer was called for a blocked private target")
	}
	if lookupCalls != 2 {
		t.Fatalf("lookupCalls = %d, want 2", lookupCalls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}
