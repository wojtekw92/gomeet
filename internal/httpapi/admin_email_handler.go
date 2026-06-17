package httpapi

import (
	"encoding/json"
	"net/http"

	"gomeet/internal/email"
)

type adminEmailTestRequest struct {
	To string `json:"to"`
}

func NewAdminEmailTestHandler(notifier *email.Notifier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var request adminEmailTestRequest
		if err := decodeJSONBody(r, &request); err != nil {
			writeJSONBodyError(w, err)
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

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "sent"})
	})
}
