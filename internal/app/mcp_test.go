package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gomeet/internal/httpapi"
	"gomeet/internal/sqlite"
)

func TestMCPIntegration(t *testing.T) {
	db := openFileSQLite(t)
	defer db.Close()
	cfg := Config{PublicURL: "https://meet.example.com"}
	handler := func() http.Handler {
		h, err := NewHandlerWithConfig(db, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := handler()
	post := func(token, origin, method string, params any) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "https://meet.example.com/mcp", strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("", "", "tools/list", nil); w.Code != 404 {
		t.Fatalf("disabled: %d", w.Code)
	}
	repo := sqlite.NewBookingRepository(db)
	user, err := repo.BootstrapAdmin("host@example.com", "Host", "test-hash")
	if err != nil {
		t.Fatal(err)
	}
	event := validPublicEventConfig()
	event.HostUserUID = user.UID
	event.PageSlug = "default"
	if err := repo.SaveEventConfig(event); err != nil {
		t.Fatal(err)
	}
	event.HostUserUID = "other"
	event.Slug = "other-event"
	if err := repo.SaveEventConfig(event); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("t", 40)
	cfg.MCP = httpapi.MCPConfig{Enabled: true, Token: token, HostEmail: user.Email, Page: "default"}
	h = handler()
	for _, bad := range []string{"", "wrong"} {
		if w := post(bad, "", "tools/list", nil); w.Code != 401 {
			t.Fatalf("unauthenticated: %d", w.Code)
		}
	}
	if w := post(token, "https://other.example.com", "tools/list", nil); w.Code != 403 {
		t.Fatalf("origin: %d", w.Code)
	}
	init := post(token, "", "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "example", "version": "1"}})
	if !strings.Contains(init.Body.String(), `"serverInfo"`) {
		t.Fatal(init.Body.String())
	}
	tools := post(token, "", "tools/list", map[string]any{}).Body.String()
	if !strings.Contains(tools, "list_bookings") || strings.Contains(tools, "create_booking") {
		t.Fatal(tools)
	}
	call := func(name string, args map[string]string, wantError bool) string {
		t.Helper()
		w := post(token, "", "tools/call", map[string]any{"name": name, "arguments": args})
		var msg struct {
			Result *struct {
				IsError bool            `json:"isError"`
				Data    json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &msg); err != nil || msg.Result == nil || msg.Result.IsError != wantError {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
		return string(msg.Result.Data)
	}
	events := call("list_event_types", map[string]string{}, false)
	if !strings.Contains(events, "https://meet.example.com/pages/default/events/intro-call") || strings.Contains(events, "other-event") {
		t.Fatal(events)
	}
	day := time.Now().UTC().AddDate(0, 0, 2)
	for day.Weekday() != time.Monday {
		day = day.AddDate(0, 0, 1)
	}
	date := day.Format(time.DateOnly)
	call("get_availability", map[string]string{"event_slug": "other-event", "date": date}, true)
	availability := func() []string {
		result := call("get_availability", map[string]string{"event_slug": "intro-call", "date": date}, false)
		var free struct {
			Slots []struct {
				Start string `json:"start"`
			} `json:"slots"`
		}
		if err := json.Unmarshal([]byte(result), &free); err != nil {
			t.Fatal(err)
		}
		var starts []string
		for _, slot := range free.Slots {
			starts = append(starts, slot.Start)
		}
		return starts
	}
	free := availability()
	if len(free) != 2 {
		t.Fatal(free)
	}
	first, second := free[0], free[1]
	args := map[string]string{"event_slug": "intro-call", "start_at": first, "customer_name": "Ada", "customer_email": "ada@example.com"}
	if w := post(token, "", "tools/call", map[string]any{"name": "create_booking", "arguments": args}); !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatal(w.Body.String())
	}
	cfg.MCP.Write = true
	h = handler()
	created := call("create_booking", args, false)
	var b struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal([]byte(created), &b); err != nil || b.UID == "" {
		t.Fatal(created)
	}
	saved, err := repo.LoadBookingByUID(b.UID)
	if err != nil {
		t.Fatal(err)
	}
	call("create_booking", args, true)
	if got := availability(); len(got) != 1 || got[0] != second {
		t.Fatal("expected second slot only", got)
	}
	window := map[string]string{"start": day.Format(time.DateOnly) + "T00:00:00Z", "end": day.AddDate(0, 0, 1).Format(time.DateOnly) + "T00:00:00Z"}
	listed := call("list_bookings", window, false)
	if !strings.Contains(listed, b.UID) || strings.Contains(listed+created, saved.ManageToken) {
		t.Fatal("missing booking or leaked manage token")
	}
	cfg.MCP.Page = "other"
	h = handler()
	call("cancel_booking", map[string]string{"uid": b.UID}, true)
	cfg.MCP.Page = "default"
	h = handler()
	call("reschedule_booking", map[string]string{"uid": b.UID, "start_at": second}, false)
	if got := availability(); len(got) != 1 || got[0] != first {
		t.Fatal("expected first slot only", got)
	}
	call("cancel_booking", map[string]string{"uid": b.UID}, false)
	if got := availability(); len(got) != 2 {
		t.Fatal("cancelled slot not released", got)
	}
}
