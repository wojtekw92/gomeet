package links

import (
	"net/url"
	"strings"
)

func Join(publicURL, path string) string {
	if path == "" {
		return strings.TrimRight(strings.TrimSpace(publicURL), "/")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	publicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if publicURL == "" {
		return path
	}
	return publicURL + path
}

func BookingManageURL(publicURL, bookingUID, manageToken string) string {
	path := "/bookings/" + url.PathEscape(bookingUID) + "/manage?token=" + url.QueryEscape(manageToken)
	return Join(publicURL, path)
}

func GuestDeclineURL(publicURL, bookingUID, guestUID, declineToken string) string {
	path := "/bookings/" + url.PathEscape(bookingUID) + "/guests/" + url.PathEscape(guestUID) + "/decline?token=" + url.QueryEscape(declineToken)
	return Join(publicURL, path)
}

func WorkspaceBookingURL(publicURL, pageSlug, bookingUID string) string {
	path := "/app/pages/" + url.PathEscape(pageSlug) + "/workspace/bookings/" + url.PathEscape(bookingUID)
	return Join(publicURL, path)
}
