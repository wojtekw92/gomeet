package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gomeet/internal/calendar"
)

type calendarRepository interface {
	SaveCalendarSource(source calendar.Source) (calendar.Source, error)
	ListCalendarSourcesForHost(hostUserUID string) ([]calendar.Source, error)
	SaveCalendarSyncResult(source calendar.Source) error
	ReplaceCalendarBusyWindows(source calendar.Source, busy []calendar.BusyWindow) error
}

type adminCalendarClient interface {
	FetchCalendar(ctx context.Context, source calendar.Source) ([]byte, error)
}

type adminCalendarSourceRequest struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

type adminCalendarSourceResponse struct {
	UID         string `json:"uid"`
	HostUserUID string `json:"host_user_uid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Enabled     bool   `json:"enabled"`
}

type adminCalendarListResponse struct {
	Calendars []adminCalendarSourceResponse `json:"calendars"`
}

type adminCalendarSyncRequest struct {
	SourceName string `json:"source_name"`
	ICal       string `json:"ical"`
	From       string `json:"from"`
	Until      string `json:"until"`
}

type adminCalendarSyncResponse struct {
	BusyWindows int    `json:"busy_windows"`
	SourceName  string `json:"source_name"`
}

func NewAdminCalendarHandler(repo calendarRepository) http.Handler {
	return NewAdminCalendarHandlerWithClient(repo, defaultAdminCalendarClient())
}

func NewAdminCalendarHandlerWithClient(repo calendarRepository, client adminCalendarClient) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostUserUID, action, name, ok := adminCalendarPath(r.URL.Path)
		if !ok {
			http.NotFound(w, r)
			return
		}

		switch {
		case action == "list" && r.Method == http.MethodGet:
			handleAdminListCalendars(w, repo, hostUserUID)
		case action == "source" && r.Method == http.MethodPut:
			handleAdminPutCalendar(w, r, repo, hostUserUID, name)
		case action == "sync" && r.Method == http.MethodPost:
			handleAdminSyncCalendar(w, r, repo, client, hostUserUID)
		default:
			w.Header().Set("Allow", adminCalendarAllowHeader(action))
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func defaultAdminCalendarClient() calendar.SourceClient {
	client := &http.Client{Timeout: 10 * time.Second}
	return calendar.SourceClient{
		ICal:   calendar.ICalFetcher{Client: client},
		CalDAV: calendar.CalDAVFetcher{Client: client},
	}
}

func adminCalendarAllowHeader(action string) string {
	switch action {
	case "list":
		return http.MethodGet
	case "source":
		return http.MethodPut
	case "sync":
		return http.MethodPost
	default:
		return http.MethodGet + ", " + http.MethodPut + ", " + http.MethodPost
	}
}

func handleAdminListCalendars(w http.ResponseWriter, repo calendarRepository, hostUserUID string) {
	sources, err := repo.ListCalendarSourcesForHost(hostUserUID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	response := adminCalendarListResponse{Calendars: make([]adminCalendarSourceResponse, 0, len(sources))}
	for _, source := range sources {
		response.Calendars = append(response.Calendars, newAdminCalendarSourceResponse(source))
	}
	writeJSON(w, response)
}

func handleAdminPutCalendar(w http.ResponseWriter, r *http.Request, repo calendarRepository, hostUserUID, name string) {
	var request adminCalendarSourceRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	if request.Name == "" {
		request.Name = name
	}
	if request.Name != name {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "calendar source name conflicts with path")
		return
	}

	source, err := repo.SaveCalendarSource(calendar.Source{
		HostUserUID: hostUserUID,
		Name:        request.Name,
		URL:         request.URL,
		Enabled:     request.Enabled,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	writeJSON(w, newAdminCalendarSourceResponse(source))
}

func handleAdminSyncCalendar(w http.ResponseWriter, r *http.Request, repo calendarRepository, client adminCalendarClient, hostUserUID string) {
	var request adminCalendarSyncRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return
	}
	from, err := time.Parse(time.RFC3339, request.From)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", fmt.Errorf("parse from: %w", err).Error())
		return
	}
	until, err := time.Parse(time.RFC3339, request.Until)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", fmt.Errorf("parse until: %w", err).Error())
		return
	}

	source, err := loadCalendarSource(repo, hostUserUID, request.SourceName)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !source.Enabled {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "calendar source is disabled")
		return
	}
	unlock := calendar.LockSourceSync(source.UID)
	defer unlock()

	data := []byte(request.ICal)
	if strings.TrimSpace(request.ICal) == "" {
		data, err = client.FetchCalendar(r.Context(), source)
		if err != nil {
			saveAdminCalendarSyncFailure(repo, source, err.Error())
			writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}

	parsed, err := calendar.ParseICal(calendar.ParseRequest{Source: source, From: from, Until: until, Data: data})
	if err != nil {
		saveAdminCalendarSyncFailure(repo, source, err.Error())
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := repo.ReplaceCalendarBusyWindows(source, parsed.Busy); err != nil {
		saveAdminCalendarSyncFailure(repo, source, err.Error())
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	writeJSON(w, adminCalendarSyncResponse{BusyWindows: len(parsed.Busy), SourceName: source.Name})
}

func saveAdminCalendarSyncFailure(repo calendarRepository, source calendar.Source, result string) {
	source.LastSyncAt = time.Now().UTC()
	source.LastSyncResult = result
	_ = repo.SaveCalendarSyncResult(source)
}

func loadCalendarSource(repo calendarRepository, hostUserUID, name string) (calendar.Source, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return calendar.Source{}, fmt.Errorf("calendar source name is required")
	}
	sources, err := repo.ListCalendarSourcesForHost(hostUserUID)
	if err != nil {
		return calendar.Source{}, err
	}
	for _, source := range sources {
		if source.Name == name {
			return source, nil
		}
	}

	return repo.SaveCalendarSource(calendar.Source{HostUserUID: hostUserUID, Name: name, Enabled: true})
}

func adminCalendarPath(path string) (hostUserUID, action, name string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "admin" && parts[1] == "users" && parts[2] != "" && parts[3] == "calendars" {
		return parts[2], "list", "", true
	}
	if len(parts) == 5 && parts[0] == "admin" && parts[1] == "users" && parts[2] != "" && parts[3] == "calendars" && parts[4] == "sync" {
		return parts[2], "sync", "", true
	}
	if len(parts) == 5 && parts[0] == "admin" && parts[1] == "users" && parts[2] != "" && parts[3] == "calendars" && parts[4] != "" {
		return parts[2], "source", parts[4], true
	}

	return "", "", "", false
}

func newAdminCalendarSourceResponse(source calendar.Source) adminCalendarSourceResponse {
	return adminCalendarSourceResponse{
		UID:         source.UID,
		HostUserUID: source.HostUserUID,
		Name:        source.Name,
		URL:         source.URL,
		Enabled:     source.Enabled,
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}
