package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"gomeet/internal/email"
)

type adminEmailTestRequest struct {
	To string `json:"to"`
}

func NewAdminEmailTestHandler(notifier *email.Notifier) http.Handler {
	return newAdminEmailTestHandler(notifier, true)
}

func newAdminEmailTestHandler(notifier *email.Notifier, smtpConfigured bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !smtpConfigured {
			writeJSONError(w, http.StatusServiceUnavailable, "smtp_unconfigured", "SMTP is not configured")
			return
		}

		request, formPost, ok := adminEmailTestRequestFromRequest(w, r)
		if !ok {
			return
		}
		if notifier == nil {
			n := email.NewNotifier(email.NoopSender{}, nil)
			notifier = &n
		}
		if err := notifier.SendTest(r.Context(), request.To); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "email_failed", err.Error())
			return
		}
		if formPost {
			http.Redirect(w, r, "/admin/status", http.StatusSeeOther)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "queued"})
	})
}

func adminEmailTestRequestFromRequest(w http.ResponseWriter, r *http.Request) (adminEmailTestRequest, bool, bool) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if err := r.ParseForm(); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_form", err.Error())
			return adminEmailTestRequest{}, true, false
		}
		return adminEmailTestRequest{To: r.FormValue("to")}, true, true
	}

	var request adminEmailTestRequest
	if err := decodeJSONBody(r, &request); err != nil {
		writeJSONBodyError(w, err)
		return adminEmailTestRequest{}, false, false
	}
	return request, false, true
}
