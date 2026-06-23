package httpapi

import (
	"testing"

	"gomeet/internal/email"
)

func TestAdminStatusSMTPVerifiedRequiresConfigAndSentDelivery(t *testing.T) {
	tests := []struct {
		name           string
		smtpConfigured bool
		deliveries     []email.Delivery
		wantDone       bool
		wantStatus     string
	}{
		{
			name:           "sent delivery without smtp config is not done",
			smtpConfigured: false,
			deliveries:     []email.Delivery{{Status: email.DeliveryStatusSent}},
			wantDone:       false,
			wantStatus:     "Not ready",
		},
		{
			name:           "smtp config without sent delivery is configured but not done",
			smtpConfigured: true,
			wantDone:       false,
			wantStatus:     "Configured",
		},
		{
			name:           "smtp config with sent delivery is done",
			smtpConfigured: true,
			deliveries:     []email.Delivery{{Status: email.DeliveryStatusSent}},
			wantDone:       true,
			wantStatus:     "Verified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := buildAdminOnboardingChecklist(adminStatusEmailRepo{deliveries: tt.deliveries}, RouterConfig{SMTPConfigured: tt.smtpConfigured})
			item := items[2]
			if item.Label != "SMTP verified" {
				t.Fatalf("item label = %q, want SMTP verified", item.Label)
			}
			if item.Done != tt.wantDone || item.Status != tt.wantStatus {
				t.Fatalf("SMTP item = %#v, want Done %t and Status %q", item, tt.wantDone, tt.wantStatus)
			}
		})
	}
}

type adminStatusEmailRepo struct {
	deliveries []email.Delivery
}

func (r adminStatusEmailRepo) ListLastEmailDeliveryResults() ([]email.Delivery, error) {
	return r.deliveries, nil
}
