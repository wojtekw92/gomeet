package payment

import (
	"strings"
	"testing"
)

func TestManualProviderCreatesCheckout(t *testing.T) {
	checkout, err := NewManualProvider().CreateCheckout()
	if err != nil {
		t.Fatalf("CreateCheckout returned error: %v", err)
	}

	if !strings.HasPrefix(checkout.ProviderID, "manual_") {
		t.Fatalf("ProviderID = %q, want manual_ prefix", checkout.ProviderID)
	}
	wantURL := "/payments/manual/" + checkout.ProviderID + "/confirm"
	if checkout.CheckoutURL != wantURL {
		t.Fatalf("CheckoutURL = %q, want %q", checkout.CheckoutURL, wantURL)
	}
}
