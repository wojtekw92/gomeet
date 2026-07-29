package calendar

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const defaultFetchMaxBytes int64 = 10 << 20

var calendarLookupIPAddr = net.DefaultResolver.LookupIPAddr

var blockedCalendarIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

type ICalFetcher struct {
	Client            *http.Client
	MaxBytes          int64
	AllowHTTP         bool
	AllowPrivateHosts bool
}

func (f ICalFetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	if err := validateFetchURL(rawURL, f.AllowHTTP); err != nil {
		return nil, err
	}
	if err := validatePublicHost(ctx, rawURL, f.AllowPrivateHosts); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build iCal request: %w", err)
	}

	resp, err := fetchHTTPClient(f.Client, f.AllowHTTP, f.AllowPrivateHosts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch iCal: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch iCal: unexpected status %s", resp.Status)
	}

	data, err := readLimited(resp.Body, fetchMaxBytes(f.MaxBytes))
	if err != nil {
		return nil, fmt.Errorf("read iCal response: %w", err)
	}

	return data, nil
}

type CalDAVFetcher struct {
	Client            *http.Client
	MaxBytes          int64
	AllowHTTP         bool
	AllowPrivateHosts bool
}

func (f CalDAVFetcher) Fetch(ctx context.Context, rawURL, username, password string) ([]byte, error) {
	if err := validateFetchURL(rawURL, f.AllowHTTP); err != nil {
		return nil, err
	}
	if err := validatePublicHost(ctx, rawURL, f.AllowPrivateHosts); err != nil {
		return nil, err
	}

	body := strings.NewReader(`<?xml version="1.0" encoding="utf-8"?>
<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop><c:calendar-data /></d:prop>
</c:calendar-query>`)
	req, err := http.NewRequestWithContext(ctx, "REPORT", rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("build CalDAV request: %w", err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "1")
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}

	resp, err := fetchHTTPClient(f.Client, f.AllowHTTP, f.AllowPrivateHosts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch CalDAV: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch CalDAV: unexpected status %s", resp.Status)
	}

	data, err := readLimited(resp.Body, fetchMaxBytes(f.MaxBytes))
	if err != nil {
		return nil, fmt.Errorf("read CalDAV response: %w", err)
	}

	calendars, err := extractCalendarData(data)
	if err != nil {
		return nil, err
	}
	if len(calendars) == 0 {
		return nil, fmt.Errorf("CalDAV response did not include calendar-data")
	}

	return bytes.Join(calendars, []byte("\n")), nil
}

type SourceClient struct {
	ICal   ICalFetcher
	CalDAV CalDAVFetcher
}

func (c SourceClient) FetchCalendar(ctx context.Context, source Source) ([]byte, error) {
	switch source.Kind {
	case SourceKindCalDAV:
		data, err := c.CalDAV.Fetch(ctx, firstNonEmpty(source.CalDAVURL, source.URL), source.Username, source.Password)
		if err == nil {
			return data, nil
		}

		icalURL := firstNonEmpty(source.FallbackICalURL, source.ICalURL)
		if icalURL == "" {
			return nil, err
		}

		data, fallbackErr := c.ICal.Fetch(ctx, icalURL)
		if fallbackErr != nil {
			return nil, fmt.Errorf("fetch CalDAV: %w; fallback iCal: %w", err, fallbackErr)
		}
		return data, nil
	case SourceKindICal, "":
		return c.ICal.Fetch(ctx, firstNonEmpty(source.ICalURL, source.URL))
	default:
		return nil, fmt.Errorf("unsupported calendar source kind %q", source.Kind)
	}
}

type calDAVMultistatus struct {
	Responses []calDAVResponse `xml:"DAV: response"`
}

type calDAVResponse struct {
	PropStats []calDAVPropStat `xml:"DAV: propstat"`
}

type calDAVPropStat struct {
	Prop calDAVProp `xml:"DAV: prop"`
}

type calDAVProp struct {
	CalendarData string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
}

func extractCalendarData(data []byte) ([][]byte, error) {
	var multistatus calDAVMultistatus
	if err := xml.Unmarshal(data, &multistatus); err != nil {
		return nil, fmt.Errorf("parse CalDAV response: %w", err)
	}

	calendars := make([][]byte, 0)
	for _, response := range multistatus.Responses {
		for _, propstat := range response.PropStats {
			calendar := strings.TrimSpace(propstat.Prop.CalendarData)
			if calendar != "" {
				calendars = append(calendars, []byte(calendar))
			}
		}
	}

	return calendars, nil
}

func validateFetchURL(rawURL string, allowHTTP bool) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse calendar URL: %w", err)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("calendar URL host is required")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if allowHTTP && parsed.Scheme == "http" {
		return nil
	}

	return fmt.Errorf("unsupported URL scheme %q", parsed.Scheme)
}

func validatePublicHost(ctx context.Context, rawURL string, allowPrivateHosts bool) error {
	if allowPrivateHosts {
		return nil
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse calendar URL: %w", err)
	}
	host := strings.TrimSpace(parsed.Hostname())
	if strings.EqualFold(host, "localhost") {
		return fmt.Errorf("calendar URL host is not allowed")
	}

	addrs, err := calendarLookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve calendar URL host: %w", err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("calendar URL host did not resolve")
	}
	for _, addr := range addrs {
		if !isPublicIP(addr.IP) {
			return fmt.Errorf("calendar URL host is not allowed")
		}
	}

	return nil
}

func isPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range blockedCalendarIPPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func readLimited(reader io.Reader, maxBytes int64) ([]byte, error) {
	limited := io.LimitReader(reader, maxBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("calendar response too large")
	}

	return data, nil
}

func fetchHTTPClient(client *http.Client, allowHTTP, allowPrivateHosts bool) *http.Client {
	if client != nil {
		cloned := *client
		cloned.Transport = fetchTransport(client.Transport, allowPrivateHosts)
		cloned.CheckRedirect = fetchCheckRedirect(client.CheckRedirect, allowHTTP, allowPrivateHosts)
		return &cloned
	}
	cloned := *http.DefaultClient
	cloned.Transport = fetchTransport(http.DefaultTransport, allowPrivateHosts)
	cloned.CheckRedirect = fetchCheckRedirect(http.DefaultClient.CheckRedirect, allowHTTP, allowPrivateHosts)
	return &cloned
}

func fetchTransport(transport http.RoundTripper, allowPrivateHosts bool) http.RoundTripper {
	if allowPrivateHosts {
		return transport
	}
	if transport == nil {
		transport = http.DefaultTransport
	}

	httpTransport, ok := transport.(*http.Transport)
	if !ok {
		return transport
	}
	cloned := httpTransport.Clone()
	baseDialContext := cloned.DialContext
	if baseDialContext == nil {
		baseDialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	cloned.DialContext = publicDialContext(baseDialContext)
	if cloned.DialTLSContext != nil {
		cloned.DialTLSContext = publicDialContext(cloned.DialTLSContext)
	}
	if cloned.DialTLS != nil {
		baseDialTLS := cloned.DialTLS
		cloned.DialTLSContext = publicDialContext(func(_ context.Context, network, address string) (net.Conn, error) {
			return baseDialTLS(network, address)
		})
		cloned.DialTLS = nil
	}
	return cloned
}

func publicDialContext(baseDialContext func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("parse calendar dial target: %w", err)
		}

		addrs, err := calendarLookupIPAddr(ctx, strings.Trim(host, "[]"))
		if err != nil {
			return nil, fmt.Errorf("resolve calendar dial target: %w", err)
		}
		if len(addrs) == 0 {
			return nil, fmt.Errorf("calendar dial target did not resolve")
		}
		for _, addr := range addrs {
			if !isPublicIP(addr.IP) {
				return nil, fmt.Errorf("calendar dial target is not allowed")
			}
		}

		var lastErr error
		for _, addr := range addrs {
			dialAddress := net.JoinHostPort(addr.IP.String(), port)
			conn, err := baseDialContext(ctx, network, dialAddress)
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

func fetchCheckRedirect(previous func(*http.Request, []*http.Request) error, allowHTTP, allowPrivateHosts bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("fetch iCal: stopped after 10 redirects")
		}
		if previous != nil {
			if err := previous(req, via); err != nil {
				return err
			}
		}
		if err := validateFetchURL(req.URL.String(), allowHTTP); err != nil {
			return err
		}

		return validatePublicHost(req.Context(), req.URL.String(), allowPrivateHosts)
	}
}

func fetchMaxBytes(maxBytes int64) int64 {
	if maxBytes > 0 {
		return maxBytes
	}
	return defaultFetchMaxBytes
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
