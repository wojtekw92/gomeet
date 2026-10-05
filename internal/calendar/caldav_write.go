package calendar

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gomeet/internal/calendarwrite"
)

const (
	davMaxResponseBytes = 1 << 20
	davMaxRedirects     = 3
	davPropfindBody     = `<?xml version="1.0" encoding="utf-8"?>
<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop>
    <d:resourcetype/>
    <d:displayname/>
    <d:current-user-principal/>
    <c:calendar-home-set/>
    <c:supported-calendar-component-set/>
  </d:prop>
</d:propfind>`
)

// CalDAVClient writes booking events to CalDAV servers such as iCloud,
// Fastmail, and Nextcloud. It applies the same public-host rules as iCal
// fetching, so a stored URL cannot reach private networks.
type CalDAVClient struct {
	Client            *http.Client
	AllowHTTP         bool
	AllowPrivateHosts bool
}

type CalDAVCalendar struct {
	URL  string
	Name string
}

// Discover finds the calendar to write to. rawURL may be a calendar URL or a
// server/account URL; for the latter the user's calendars are listed and the
// one named preferredName (or the first event calendar) is chosen.
func (c CalDAVClient) Discover(ctx context.Context, rawURL, username, password, preferredName string) (CalDAVCalendar, error) {
	rawURL = strings.TrimSpace(rawURL)
	starts := []string{rawURL}
	if parsed, err := url.Parse(rawURL); err == nil && (parsed.Path == "" || parsed.Path == "/") {
		starts = append(starts, strings.TrimRight(rawURL, "/")+"/.well-known/caldav")
	}

	var lastErr error
	for _, start := range starts {
		calendar, err := c.discoverFrom(ctx, start, username, password, preferredName)
		if err == nil {
			return calendar, nil
		}
		if errors.Is(err, errDAVCredentials) || errors.Is(err, errDAVNoCalendar) {
			return CalDAVCalendar{}, err
		}
		lastErr = err
	}
	return CalDAVCalendar{}, lastErr
}

var (
	errDAVCredentials = errors.New("the CalDAV server rejected the username or app password")
	errDAVNoCalendar  = errors.New("no calendar found")
)

func (c CalDAVClient) discoverFrom(ctx context.Context, start, username, password, preferredName string) (CalDAVCalendar, error) {
	startURL, responses, err := c.propfind(ctx, start, "0", username, password)
	if err != nil {
		return CalDAVCalendar{}, err
	}
	if len(responses) == 0 {
		return CalDAVCalendar{}, fmt.Errorf("CalDAV server returned no properties for %s", start)
	}
	first := responses[0]
	if first.isCalendar() {
		return CalDAVCalendar{URL: startURL.String(), Name: first.name()}, nil
	}

	home := first.prop().Home.Href
	if home == "" {
		principal := first.prop().Principal.Href
		if principal == "" {
			return CalDAVCalendar{}, fmt.Errorf("%s is not a CalDAV calendar or account URL", start)
		}
		principalURL, principalResponses, err := c.propfind(ctx, resolveHref(startURL, principal), "0", username, password)
		if err != nil {
			return CalDAVCalendar{}, err
		}
		if len(principalResponses) > 0 {
			home = principalResponses[0].prop().Home.Href
		}
		startURL = principalURL
	}
	if home == "" {
		return CalDAVCalendar{}, fmt.Errorf("CalDAV server did not report a calendar home")
	}

	homeURL, calendars, err := c.propfind(ctx, resolveHref(startURL, home), "1", username, password)
	if err != nil {
		return CalDAVCalendar{}, err
	}
	var names []string
	var firstEventCalendar *CalDAVCalendar
	for _, response := range calendars {
		if !response.isCalendar() || !response.supportsEvents() {
			continue
		}
		found := CalDAVCalendar{URL: resolveHref(homeURL, response.Href), Name: response.name()}
		names = append(names, found.Name)
		if preferredName != "" && strings.EqualFold(strings.TrimSpace(found.Name), strings.TrimSpace(preferredName)) {
			return found, nil
		}
		if firstEventCalendar == nil {
			firstEventCalendar = &found
		}
	}
	if firstEventCalendar == nil {
		return CalDAVCalendar{}, fmt.Errorf("%w: the account has no event calendars", errDAVNoCalendar)
	}
	if preferredName != "" {
		return CalDAVCalendar{}, fmt.Errorf("%w named %q; available: %s", errDAVNoCalendar, preferredName, strings.Join(names, ", "))
	}
	return *firstEventCalendar, nil
}

// propfind follows redirects by hand: Go's client would turn PROPFIND into GET.
func (c CalDAVClient) propfind(ctx context.Context, rawURL, depth, username, password string) (*url.URL, []davResponse, error) {
	current := rawURL
	for redirects := 0; ; redirects++ {
		if err := c.checkURL(ctx, current); err != nil {
			return nil, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "PROPFIND", current, strings.NewReader(davPropfindBody))
		if err != nil {
			return nil, nil, fmt.Errorf("build CalDAV request: %w", err)
		}
		req.Header.Set("Content-Type", "application/xml; charset=utf-8")
		req.Header.Set("Depth", depth)
		req.SetBasicAuth(username, password)

		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to CalDAV server: %w", err)
		}
		body, readErr := readLimited(resp.Body, davMaxResponseBytes)
		resp.Body.Close()

		switch {
		case isRedirect(resp.StatusCode):
			location, err := resp.Location()
			if err != nil || redirects >= davMaxRedirects {
				return nil, nil, fmt.Errorf("CalDAV server redirected too often or without a location")
			}
			current = location.String()
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return nil, nil, errDAVCredentials
		case resp.StatusCode != http.StatusMultiStatus:
			return nil, nil, fmt.Errorf("CalDAV server answered %s for %s", resp.Status, current)
		case readErr != nil:
			return nil, nil, fmt.Errorf("read CalDAV response: %w", readErr)
		}

		var multistatus davMultistatus
		if err := xml.Unmarshal(body, &multistatus); err != nil {
			return nil, nil, fmt.Errorf("parse CalDAV response: %w", err)
		}
		requestURL, _ := url.Parse(current)
		return requestURL, multistatus.Responses, nil
	}
}

// Target returns the writer target for one connected calendar.
func (c CalDAVClient) Target(connection CalDAVConnection) calendarwrite.Target {
	return caldavTarget{client: c, connection: connection}
}

type caldavTarget struct {
	client     CalDAVClient
	connection CalDAVConnection
}

func (t caldavTarget) PutEvent(ctx context.Context, event calendarwrite.Event) error {
	err := t.client.send(ctx, http.MethodPut, t.eventURL(event.ID), t.connection, event.ICS(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("write CalDAV event: %w", err)
	}
	return nil
}

func (t caldavTarget) DeleteEvent(ctx context.Context, eventID string) error {
	err := t.client.send(ctx, http.MethodDelete, t.eventURL(eventID), t.connection, "")
	var statusErr davStatusError
	if errors.As(err, &statusErr) && (statusErr.code == http.StatusNotFound || statusErr.code == http.StatusGone) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete CalDAV event: %w", err)
	}
	return nil
}

func (t caldavTarget) eventURL(eventID string) string {
	return strings.TrimRight(t.connection.CalendarURL, "/") + "/" + url.PathEscape(eventID) + ".ics"
}

type davStatusError struct {
	code   int
	status string
}

func (e davStatusError) Error() string {
	if e.code == http.StatusUnauthorized || e.code == http.StatusForbidden {
		return errDAVCredentials.Error() + " (" + e.status + ")"
	}
	return "CalDAV server answered " + e.status
}

func (c CalDAVClient) send(ctx context.Context, method, rawURL string, connection CalDAVConnection, body string) error {
	if err := c.checkURL(ctx, rawURL); err != nil {
		return err
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return err
	}
	if body != "" {
		req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	}
	req.SetBasicAuth(connection.Username, connection.Password)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, davMaxResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return davStatusError{code: resp.StatusCode, status: resp.Status}
}

func (c CalDAVClient) checkURL(ctx context.Context, rawURL string) error {
	if err := validateFetchURL(rawURL, c.AllowHTTP); err != nil {
		return err
	}
	return validatePublicHost(ctx, rawURL, c.AllowPrivateHosts)
}

func (c CalDAVClient) httpClient() *http.Client {
	base := c.Client
	if base == nil {
		base = &http.Client{Timeout: 15 * time.Second}
	}
	client := fetchHTTPClient(base, c.AllowHTTP, c.AllowPrivateHosts)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func resolveHref(base *url.URL, href string) string {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return href
	}
	return base.ResolveReference(ref).String()
}

type davMultistatus struct {
	Responses []davResponse `xml:"DAV: response"`
}

type davResponse struct {
	Href      string        `xml:"DAV: href"`
	PropStats []davPropStat `xml:"DAV: propstat"`
}

type davPropStat struct {
	Prop   davProp `xml:"DAV: prop"`
	Status string  `xml:"DAV: status"`
}

type davProp struct {
	DisplayName  string `xml:"DAV: displayname"`
	ResourceType struct {
		Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Principal  davHref `xml:"DAV: current-user-principal"`
	Home       davHref `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	Components struct {
		Comps []struct {
			Name string `xml:"name,attr"`
		} `xml:"urn:ietf:params:xml:ns:caldav comp"`
	} `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
}

type davHref struct {
	Href string `xml:"DAV: href"`
}

// prop merges the successful propstat blocks of a response.
func (r davResponse) prop() davProp {
	var merged davProp
	for _, propStat := range r.PropStats {
		if propStat.Status != "" && !strings.Contains(propStat.Status, " 200") {
			continue
		}
		p := propStat.Prop
		if p.DisplayName != "" {
			merged.DisplayName = p.DisplayName
		}
		if p.ResourceType.Calendar != nil {
			merged.ResourceType.Calendar = p.ResourceType.Calendar
		}
		if p.Principal.Href != "" {
			merged.Principal = p.Principal
		}
		if p.Home.Href != "" {
			merged.Home = p.Home
		}
		merged.Components.Comps = append(merged.Components.Comps, p.Components.Comps...)
	}
	return merged
}

func (r davResponse) isCalendar() bool {
	return r.prop().ResourceType.Calendar != nil
}

// supportsEvents is true unless the server says the calendar holds only
// other components, such as tasks.
func (r davResponse) supportsEvents() bool {
	comps := r.prop().Components.Comps
	if len(comps) == 0 {
		return true
	}
	for _, comp := range comps {
		if strings.EqualFold(comp.Name, "VEVENT") {
			return true
		}
	}
	return false
}

func (r davResponse) name() string {
	if name := strings.TrimSpace(r.prop().DisplayName); name != "" {
		return name
	}
	parts := strings.Split(strings.Trim(r.Href, "/"), "/")
	return parts[len(parts)-1]
}

type CalDAVWriterRepository interface {
	calendarwrite.Repository
	ListCalDAVConnections() ([]CalDAVConnection, error)
	SaveCalDAVConnectionResult(hostUserUID, errorText string, at time.Time) error
}

// CalDAVWriter keeps each connected CalDAV calendar in step with GoMeet.
type CalDAVWriter struct {
	Repo      CalDAVWriterRepository
	Client    CalDAVClient
	PublicURL string
}

func (w CalDAVWriter) Run(ctx context.Context, now time.Time) error {
	connections, err := w.Repo.ListCalDAVConnections()
	if err != nil {
		return fmt.Errorf("list caldav connections: %w", err)
	}

	var errs []error
	for _, connection := range connections {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		pending, err := calendarwrite.Pending(w.Repo, calendarwrite.ProviderCalDAV, connection.HostUserUID, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(pending) == 0 {
			continue
		}
		err = calendarwrite.Apply(ctx, w.Repo, calendarwrite.ProviderCalDAV, w.Client.Target(connection), pending, w.PublicURL, now)
		if saveErr := w.Repo.SaveCalDAVConnectionResult(connection.HostUserUID, calendarwrite.LastErrorText(err), now); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("caldav calendar for %s: %w", connection.HostUserUID, err))
		}
	}
	return errors.Join(errs...)
}
