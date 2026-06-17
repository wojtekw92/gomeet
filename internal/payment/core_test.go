package payment

import (
	"net/url"
	"testing"
	"time"
)

func TestBuildCheckoutURLReplacesPlaceholders(t *testing.T) {
	expiresAt := time.Date(2026, 6, 15, 12, 30, 0, 0, time.FixedZone("CEST", 2*60*60))
	template := "https://pay.example/checkout?booking={booking_uid}&ref={provider_ref}&amount={amount_cents}&currency={currency}&name={customer_name}&email={customer_email}&success={success_url}&failure={failure_url}&webhook={webhook_url}&expires={expires_at}"

	checkoutURL, err := BuildCheckoutURL(template, CheckoutURLData{
		BookingUID:    "book_123",
		ProviderRef:   "provider 456",
		AmountCents:   2599,
		Currency:      "PLN",
		CustomerName:  "Ada Lovelace",
		CustomerEmail: "ada@example.com",
		SuccessURL:    "https://app.example/success?booking=book_123",
		FailureURL:    "https://app.example/failure",
		WebhookURL:    "https://app.example/webhooks/payments",
		ExpiresAt:     expiresAt,
	})
	if err != nil {
		t.Fatalf("BuildCheckoutURL returned error: %v", err)
	}

	parsed, err := url.Parse(checkoutURL)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	query := parsed.Query()

	checks := map[string]string{
		"booking":  "book_123",
		"ref":      "provider 456",
		"amount":   "2599",
		"currency": "PLN",
		"name":     "Ada Lovelace",
		"email":    "ada@example.com",
		"success":  "https://app.example/success?booking=book_123",
		"failure":  "https://app.example/failure",
		"webhook":  "https://app.example/webhooks/payments",
		"expires":  "2026-06-15T10:30:00Z",
	}
	for key, want := range checks {
		if got := query.Get(key); got != want {
			t.Fatalf("query %q = %q, want %q", key, got, want)
		}
	}
}

func TestBuildCheckoutURLRejectsNonHTTPURL(t *testing.T) {
	_, err := BuildCheckoutURL("ftp://pay.example/checkout?booking={booking_uid}", CheckoutURLData{BookingUID: "book_123"})
	if err == nil {
		t.Fatal("BuildCheckoutURL returned nil error")
	}
}

func TestBuildCheckoutURLRejectsRelativeURL(t *testing.T) {
	_, err := BuildCheckoutURL("/checkout?booking={booking_uid}", CheckoutURLData{BookingUID: "book_123"})
	if err == nil {
		t.Fatal("BuildCheckoutURL returned nil error")
	}
}

func TestBuildCheckoutURLRejectsUnresolvedPlaceholder(t *testing.T) {
	_, err := BuildCheckoutURL("https://pay.example/checkout?unknown={unknown}", CheckoutURLData{})
	if err == nil {
		t.Fatal("BuildCheckoutURL returned nil error")
	}
}

func TestCallbackParamsSignatureIgnoresOrderingAndSignatureParam(t *testing.T) {
	secret := []byte("secret")
	params := url.Values{
		"booking_uid":  {"book_123"},
		"provider_ref": {"pay_456"},
		"status":       {"paid"},
	}
	signature := SignCallbackParams(secret, params)

	orderedDifferently := url.Values{
		"signature":    {"ignored"},
		"status":       {"paid"},
		"provider_ref": {"pay_456"},
		"booking_uid":  {"book_123"},
	}
	if !VerifyCallbackParams(secret, orderedDifferently, signature) {
		t.Fatal("VerifyCallbackParams returned false")
	}

	tampered := url.Values{
		"booking_uid":  {"book_123"},
		"provider_ref": {"pay_456"},
		"status":       {"failed"},
	}
	if VerifyCallbackParams(secret, tampered, signature) {
		t.Fatal("VerifyCallbackParams returned true for tampered params")
	}
}

func TestWebhookBodySignature(t *testing.T) {
	secret := []byte("secret")
	body := []byte(`{"event":"payment.paid","booking_uid":"book_123"}`)
	signature := SignWebhookBody(secret, body)

	if !VerifyWebhookBodySignature(secret, body, signature) {
		t.Fatal("VerifyWebhookBodySignature returned false")
	}
	if VerifyWebhookBodySignature(secret, []byte(`{"event":"payment.failed"}`), signature) {
		t.Fatal("VerifyWebhookBodySignature returned true for tampered body")
	}
}
