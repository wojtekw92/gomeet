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

func TestICalFetcherRejectsNonPublicIP(t *testing.T) {
	tests := []string{
		"https://127.0.0.1/calendar.ics",
		"https://100.64.0.1/calendar.ics",
		"https://198.18.0.1/calendar.ics",
		"https://203.0.113.1/calendar.ics",
		"https://224.0.0.1/calendar.ics",
		"https://[::1]/calendar.ics",
		"https://[fc00::1]/calendar.ics",
		"https://[fe80::1]/calendar.ics",
		"https://[2001:db8::1]/calendar.ics",
		"https://[ff02::1]/calendar.ics",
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

func TestIsPublicIP(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		want bool
	}{
		{name: "IPv4 unspecified", ip: "0.0.0.0", want: false},
		{name: "IPv4 private", ip: "10.0.0.1", want: false},
		{name: "IPv4 CGNAT", ip: "100.64.0.1", want: false},
		{name: "IPv4 CGNAT upper boundary", ip: "100.127.255.255", want: false},
		{name: "IPv4 after CGNAT", ip: "100.128.0.1", want: true},
		{name: "IPv4 loopback", ip: "127.0.0.1", want: false},
		{name: "IPv4 link-local", ip: "169.254.1.1", want: false},
		{name: "IPv4 private class B", ip: "172.16.0.1", want: false},
		{name: "IPv4 protocol assignments", ip: "192.0.0.1", want: false},
		{name: "IPv4 documentation TEST-NET-1", ip: "192.0.2.1", want: false},
		{name: "IPv4 private class C", ip: "192.168.1.1", want: false},
		{name: "IPv4 benchmarking", ip: "198.18.0.1", want: false},
		{name: "IPv4 documentation TEST-NET-2", ip: "198.51.100.1", want: false},
		{name: "IPv4 documentation TEST-NET-3", ip: "203.0.113.1", want: false},
		{name: "IPv4 multicast", ip: "224.0.0.1", want: false},
		{name: "IPv4 reserved", ip: "240.0.0.1", want: false},
		{name: "IPv4 public DNS", ip: "8.8.8.8", want: true},
		{name: "IPv4 public example host", ip: "93.184.216.34", want: true},
		{name: "IPv6 unspecified", ip: "::", want: false},
		{name: "IPv6 loopback", ip: "::1", want: false},
		{name: "IPv6 IPv4-mapped loopback", ip: "::ffff:127.0.0.1", want: false},
		{name: "IPv6 discard-only", ip: "100::1", want: false},
		{name: "IPv6 benchmarking", ip: "2001:2::1", want: false},
		{name: "IPv6 documentation", ip: "2001:db8::1", want: false},
		{name: "IPv6 documentation 3fff", ip: "3fff::1", want: false},
		{name: "IPv6 unique-local", ip: "fd00::1", want: false},
		{name: "IPv6 link-local", ip: "fe80::1", want: false},
		{name: "IPv6 deprecated site-local", ip: "fec0::1", want: false},
		{name: "IPv6 multicast", ip: "ff02::1", want: false},
		{name: "IPv6 public DNS", ip: "2001:4860:4860::8888", want: true},
		{name: "IPv6 public CDN", ip: "2606:4700:4700::1111", want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isPublicIP(net.ParseIP(test.ip)); got != test.want {
				t.Fatalf("isPublicIP(%q) = %v, want %v", test.ip, got, test.want)
			}
		})
	}
}

func TestICalFetcherRejectsNonPublicRedirect(t *testing.T) {
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusFound,
			Status:     "302 Found",
			Header:     http.Header{"Location": []string{"https://100.64.0.1/calendar.ics"}},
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

func TestICalFetcherRejectsNonPublicDialTargetAfterRebinding(t *testing.T) {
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
		return []net.IPAddr{{IP: net.ParseIP("198.18.0.1")}}, nil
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
		t.Fatal("dialer was called for a blocked non-public target")
	}
	if lookupCalls != 2 {
		t.Fatalf("lookupCalls = %d, want 2", lookupCalls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}
