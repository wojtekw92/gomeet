package app

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"gomeet/internal/email"
	"gomeet/internal/google"
	"gomeet/internal/httpapi"
	"gomeet/internal/sqlite"
)

type Config struct {
	OIDC                             httpapi.OIDCConfig
	MCP                              httpapi.MCPConfig
	EmailSender                      email.Sender
	PublicURL                        string
	SecureCookies                    bool
	SMTPConfigured                   bool
	HTTPSetupEnabled                 bool
	Version                          string
	EmailWorkerDisabled              bool
	EmailWorkerInterval              time.Duration
	EmailWorkerBatchSize             int
	EmailDeliveryStaleTimeout        time.Duration
	EmailWorkerLastRun               func() time.Time
	PendingPaidBookingExpiryInterval time.Duration
	PendingPaidBookingExpiryLastRun  func() time.Time
	CalendarSyncInterval             time.Duration
	CalendarSyncLastRun              func() time.Time
	CalendarFreshnessThreshold       time.Duration
	TrustedProxyCIDRs                []netip.Prefix
	GoogleOAuth                      google.OAuthConfig
}

func NewHandler(db *sql.DB) (http.Handler, error) {
	return NewHandlerWithConfig(db, Config{HTTPSetupEnabled: true})
}

func NewHandlerWithConfig(db *sql.DB, config Config) (http.Handler, error) {
	if db == nil {
		return nil, fmt.Errorf("database is required")
	}
	if err := config.MCP.Validate(config.OIDC.Enabled); err != nil {
		return nil, err
	}
	if err := sqlite.Migrate(db); err != nil {
		return nil, fmt.Errorf("migrate database: %w", err)
	}

	repo := sqlite.NewBookingRepository(db)
	identity, err := httpapi.NewIdentityProvider(repo, config.OIDC, config.PublicURL, config.SecureCookies)
	if err != nil {
		return nil, err
	}
	sender := config.EmailSender
	if sender == nil {
		sender = email.NoopSender{}
	}
	notifier := email.NewNotifierWithPublicURL(sender, repo, config.PublicURL)
	return httpapi.NewRouterWithEmailConfig(repo, &notifier, httpapi.RouterConfig{
		Identity:                         identity,
		MCP:                              config.MCP,
		PublicURL:                        config.PublicURL,
		SecureCookies:                    config.SecureCookies,
		SMTPConfigured:                   config.SMTPConfigured,
		HTTPSetupEnabled:                 config.HTTPSetupEnabled,
		Version:                          config.Version,
		EmailWorkerDisabled:              config.EmailWorkerDisabled,
		EmailWorkerInterval:              config.EmailWorkerInterval,
		EmailWorkerBatchSize:             config.EmailWorkerBatchSize,
		EmailDeliveryStaleTimeout:        config.EmailDeliveryStaleTimeout,
		EmailWorkerLastRun:               config.EmailWorkerLastRun,
		PendingPaidBookingExpiryInterval: config.PendingPaidBookingExpiryInterval,
		PendingPaidBookingExpiryLastRun:  config.PendingPaidBookingExpiryLastRun,
		CalendarSyncInterval:             config.CalendarSyncInterval,
		CalendarSyncLastRun:              config.CalendarSyncLastRun,
		CalendarFreshnessThreshold:       config.CalendarFreshnessThreshold,
		TrustedProxyCIDRs:                config.TrustedProxyCIDRs,
		GoogleOAuth:                      config.GoogleOAuth,
	}), nil
}
