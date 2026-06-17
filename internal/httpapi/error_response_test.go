package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func assertJSONError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code, messageContains string) {
	t.Helper()

	if recorder.Code != status {
		t.Fatalf("status = %d, want %d, body %s", recorder.Code, status, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}

	var response errorResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode error response: %v, body %s", err, recorder.Body.String())
	}
	if response.Error.Code != code {
		t.Fatalf("error code = %q, want %q", response.Error.Code, code)
	}
	if response.Error.Status != status {
		t.Fatalf("error status = %d, want %d", response.Error.Status, status)
	}
	if !strings.Contains(response.Error.Message, messageContains) {
		t.Fatalf("error message = %q, want it to contain %q", response.Error.Message, messageContains)
	}
}
