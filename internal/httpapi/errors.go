package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
)

type errorResponse struct {
	Error errorResponseBody `json:"error"`
}

type errorResponseBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func writeJSONBodyError(w http.ResponseWriter, err error) {
	status := jsonBodyErrorStatus(err)
	code := "invalid_json"
	if errors.Is(err, errJSONBodyTooLarge) {
		code = "payload_too_large"
	}

	writeJSONError(w, status, code, err.Error())
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorResponse{Error: errorResponseBody{
		Code:    code,
		Message: message,
		Status:  status,
	}})
}

func errorCodeForStatus(status int) string {
	switch status {
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusInternalServerError:
		return "internal_error"
	default:
		return "invalid_request"
	}
}
