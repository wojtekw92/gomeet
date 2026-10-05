package calendar

import "time"

// CalDAVConnection is a host's calendar that GoMeet writes bookings into.
// Password is an app-specific password; it is stored like iCal source URLs.
type CalDAVConnection struct {
	HostUserUID  string
	CalendarURL  string
	CalendarName string
	Username     string
	Password     string
	ConnectedAt  time.Time
	LastResultAt time.Time
	LastError    string
}
