package calendar

import "time"

type SourceKind string

const (
	SourceKindICal   SourceKind = "ical"
	SourceKindCalDAV SourceKind = "caldav"
)

type Source struct {
	UID                      string
	HostUserUID              string
	Name                     string
	URL                      string
	Kind                     SourceKind
	CalDAVURL                string
	Username                 string
	Password                 string
	ICalURL                  string
	FallbackICalURL          string
	Enabled                  bool
	LastSyncAt               time.Time
	LastSyncResult           string
	LastSuccessfulSyncAt     time.Time
	LastSuccessfulSyncResult string
	LastFailedSyncAt         time.Time
	LastFailedSyncResult     string
	ImportedBusy             int
}

type BusyWindow struct {
	SourceUID string
	EventUID  string
	Summary   string
	Start     time.Time
	End       time.Time
}

type ParseRequest struct {
	Source Source
	From   time.Time
	Until  time.Time
	Data   []byte
}

type ParseResult struct {
	Busy []BusyWindow
}

type SyncRequest struct {
	Sources []Source
	From    time.Time
	Until   time.Time
}

type SyncResult struct {
	Busy []BusyWindow
}
