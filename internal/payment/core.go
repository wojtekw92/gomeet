package payment

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type CheckoutURLData struct {
	BookingUID    string
	ProviderRef   string
	AmountCents   int64
	Currency      string
	CustomerName  string
	CustomerEmail string
	SuccessURL    string
	FailureURL    string
	WebhookURL    string
	ExpiresAt     time.Time
}

func BuildCheckoutURL(template string, data CheckoutURLData) (string, error) {
	values := map[string]string{
		"booking_uid":    data.BookingUID,
		"provider_ref":   data.ProviderRef,
		"amount_cents":   strconv.FormatInt(data.AmountCents, 10),
		"currency":       data.Currency,
		"customer_name":  data.CustomerName,
		"customer_email": data.CustomerEmail,
		"success_url":    data.SuccessURL,
		"failure_url":    data.FailureURL,
		"webhook_url":    data.WebhookURL,
		"expires_at":     formatCheckoutExpiresAt(data.ExpiresAt),
	}

	checkoutURL := template
	for placeholder, value := range values {
		checkoutURL = strings.ReplaceAll(checkoutURL, "{"+placeholder+"}", url.QueryEscape(value))
	}

	if unresolvedPlaceholder.MatchString(checkoutURL) {
		return "", fmt.Errorf("checkout url has unresolved placeholder")
	}
	if err := ValidateAbsoluteHTTPURL(checkoutURL); err != nil {
		return "", fmt.Errorf("checkout url: %w", err)
	}

	return checkoutURL, nil
}

func ValidateAbsoluteHTTPURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}
	if !parsed.IsAbs() || parsed.Host == "" {
		return fmt.Errorf("must be an absolute url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("must use http or https")
	}

	return nil
}

func SignCallbackParams(secret []byte, params url.Values) string {
	return signHMACSHA256(secret, []byte(canonicalCallbackParams(params)))
}

func VerifyCallbackParams(secret []byte, params url.Values, signature string) bool {
	return equalSignature(SignCallbackParams(secret, params), signature)
}

func SignWebhookBody(secret []byte, body []byte) string {
	return signHMACSHA256(secret, body)
}

func VerifyWebhookBodySignature(secret []byte, body []byte, signature string) bool {
	return equalSignature(SignWebhookBody(secret, body), signature)
}

func formatCheckoutExpiresAt(expiresAt time.Time) string {
	if expiresAt.IsZero() {
		return ""
	}

	return expiresAt.UTC().Format(time.RFC3339)
}

func canonicalCallbackParams(params url.Values) string {
	copyParams := make(url.Values, len(params))
	for key, values := range params {
		if key == "signature" {
			continue
		}

		copyValues := append([]string(nil), values...)
		sort.Strings(copyValues)
		copyParams[key] = copyValues
	}

	return copyParams.Encode()
}

func signHMACSHA256(secret []byte, message []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(message)
	return hex.EncodeToString(mac.Sum(nil))
}

func equalSignature(expected string, actual string) bool {
	expectedBytes, err := hex.DecodeString(expected)
	if err != nil {
		return false
	}
	actualBytes, err := hex.DecodeString(actual)
	if err != nil {
		return false
	}

	return hmac.Equal(expectedBytes, actualBytes)
}

var unresolvedPlaceholder = regexp.MustCompile(`\{[a-z_]+\}`)
