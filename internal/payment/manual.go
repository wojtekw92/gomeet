package payment

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

type Checkout struct {
	ProviderID  string
	CheckoutURL string
}

type ManualProvider struct{}

func NewManualProvider() ManualProvider {
	return ManualProvider{}
}

func (p ManualProvider) CreateCheckout() (Checkout, error) {
	providerID, err := manualProviderID()
	if err != nil {
		return Checkout{}, fmt.Errorf("generate manual payment id: %w", err)
	}

	return Checkout{
		ProviderID:  providerID,
		CheckoutURL: "/payments/manual/" + providerID + "/confirm",
	}, nil
}

func manualProviderID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}

	return "manual_" + hex.EncodeToString(bytes[:]), nil
}
