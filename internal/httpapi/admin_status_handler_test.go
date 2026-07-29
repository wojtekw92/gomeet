package httpapi

import (
	"testing"
	"time"

	"gomeet/internal/email"
	"gomeet/internal/webui"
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

func TestAdminStatusUsesConfiguredEmailStaleTimeout(t *testing.T) {
	repo := &staleCutoffRepo{}
	before := time.Now().UTC().Add(-42 * time.Minute)

	buildAdminStatusPage(repo, RouterConfig{EmailDeliveryStaleTimeout: 42 * time.Minute})

	after := time.Now().UTC().Add(-42 * time.Minute)
	if repo.cutoff.Before(before) || repo.cutoff.After(after) {
		t.Fatalf("cutoff = %v, want between %v and %v", repo.cutoff, before, after)
	}
}

func TestAdminReadinessSummaryDoesNotClaimProductionReadiness(t *testing.T) {
	title, copy := adminReadinessSummary([]webui.OnboardingChecklistItem{{Done: true}})
	if title != "Application setup ready" {
		t.Fatalf("title = %q, want application setup readiness", title)
	}
	if copy != "In-app checks are complete. Production still requires verified HTTPS, edge protection, backup and restore, monitoring, and rollback evidence." {
		t.Fatalf("copy = %q, want production evidence reminder", copy)
	}
}

type adminStatusEmailRepo struct {
	deliveries []email.Delivery
}

func (r adminStatusEmailRepo) ListLastEmailDeliveryResults() ([]email.Delivery, error) {
	return r.deliveries, nil
}

type staleCutoffRepo struct {
	cutoff time.Time
}

func (r *staleCutoffRepo) CountStaleInProgressEmailDeliveries(cutoff time.Time) (int, error) {
	r.cutoff = cutoff
	return 0, nil
}
