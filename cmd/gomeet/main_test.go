package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gomeet/internal/app"
	"gomeet/internal/auth"
	"gomeet/internal/email"
	"gomeet/internal/sqlite"
)

func TestBuildVersionIncludesCommit(t *testing.T) {
	originalVersion, originalCommit := version, commit
	version, commit = "v1.2.3", "abc123"
	t.Cleanup(func() {
		version, commit = originalVersion, originalCommit
	})

	if got := buildVersion(); got != "v1.2.3 (abc123)" {
		t.Fatalf("buildVersion() = %q, want %q", got, "v1.2.3 (abc123)")
	}
}

func TestRunImmediateCommandPrintsVersion(t *testing.T) {
	originalVersion, originalCommit := version, commit
	version, commit = "v1.2.3", "abc123"
	t.Cleanup(func() {
		version, commit = originalVersion, originalCommit
	})

	var output bytes.Buffer
	if !runImmediateCommand([]string{"version"}, &output) {
		t.Fatalf("runImmediateCommand returned false, want true")
	}
	if got := output.String(); got != "v1.2.3 (abc123)\n" {
		t.Fatalf("output = %q, want %q", got, "v1.2.3 (abc123)\n")
	}
}

func TestVersionCommandRunsWithoutProductionConfigOrDatabase(t *testing.T) {
	if os.Getenv("GOMEET_VERSION_COMMAND_HELPER") == "1" {
		version, commit = "v1.2.3", "0123456789abcdef"
		os.Args = []string{"gomeet", "version"}
		main()
		os.Exit(0)
	}

	cmd := exec.Command(os.Args[0], "-test.run=TestVersionCommandRunsWithoutProductionConfigOrDatabase")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"GOMEET_VERSION_COMMAND_HELPER=1",
		"GOMEET_ENV=production",
		"GOMEET_DB_PATH=/nonexistent/gomeet.db",
		"GOMEET_PUBLIC_URL=",
		"GOMEET_SMTP_HOST=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gomeet version failed: %v\n%s", err, output)
	}
	if got := string(output); got != "v1.2.3 (0123456789abcdef)\n" {
		t.Fatalf("output = %q, want %q", got, "v1.2.3 (0123456789abcdef)\n")
	}
}

func TestEmailWorkerIsDisabledWithoutSMTP(t *testing.T) {
	if !shouldDisableEmailWorker(config{}) {
		t.Fatalf("worker enabled without SMTP")
	}
	if shouldDisableEmailWorker(config{SMTPEnabled: true}) {
		t.Fatalf("worker disabled with SMTP configured")
	}
	if !shouldDisableEmailWorker(config{SMTPEnabled: true, EmailWorkerDisabled: true}) {
		t.Fatalf("explicit worker disable ignored")
	}
}

func TestRunBootstrapAdminRejectsShortPassword(t *testing.T) {
	err := runBootstrapAdmin(nil, []string{"-email", "admin@example.com", "-name", "Admin", "-password", "short"})

	if err == nil || !strings.Contains(err.Error(), "at least 8 characters") {
		t.Fatalf("runBootstrapAdmin error = %v, want minimum password length error", err)
	}
}

func TestRunResetPasswordRejectsShortPassword(t *testing.T) {
	err := runResetPassword(nil, []string{"-email", "admin@example.com", "-password", "short"})

	if err == nil || !strings.Contains(err.Error(), "at least 8 characters") {
		t.Fatalf("runResetPassword error = %v, want minimum password length error", err)
	}
}

func TestRunResetPasswordUpdatesPasswordAndDeletesSessions(t *testing.T) {
	db, err := openSQLiteDatabase(filepath.Join(t.TempDir(), "gomeet.db"))
	if err != nil {
		t.Fatalf("openSQLiteDatabase returned error: %v", err)
	}
	defer db.Close()
	if err := sqlite.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	oldHash, err := auth.HashPassword("old-password")
	if err != nil {
		t.Fatalf("hash old password: %v", err)
	}
	repo := sqlite.NewBookingRepository(db)
	user, err := repo.BootstrapAdmin("admin@example.com", "Admin", oldHash)
	if err != nil {
		t.Fatalf("BootstrapAdmin returned error: %v", err)
	}
	if err := repo.CreateSession("session-hash", user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession returned error: %v", err)
	}

	if err := runResetPassword(db, []string{"-email", "ADMIN@example.com", "-password", "new-password"}); err != nil {
		t.Fatalf("runResetPassword returned error: %v", err)
	}

	user, err = repo.LoadLoginUserByEmail("admin@example.com")
	if err != nil {
		t.Fatalf("LoadLoginUserByEmail returned error: %v", err)
	}
	if !auth.CheckPassword(user.PasswordHash, "new-password") {
		t.Fatalf("new password does not match stored hash")
	}
	if _, err := repo.LoadSession("session-hash", time.Now()); err == nil {
		t.Fatalf("LoadSession returned nil error, want deleted session")
	}
}

func TestConfigFromEnvUsesDefaults(t *testing.T) {
	t.Setenv("GOMEET_ENV", "")
	t.Setenv("GOMEET_ADDR", "")
	t.Setenv("GOMEET_DB_PATH", "")
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "")
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "")
	t.Setenv("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", "")
	t.Setenv("GOMEET_CALENDAR_SYNC_INTERVAL", "")
	t.Setenv("GOMEET_SECURE_COOKIES", "")
	t.Setenv("GOMEET_TRUSTED_PROXY_CIDRS", "")
	clearSMTPEnv(t)

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if config.Addr != ":8080" {
		t.Fatalf("Addr = %q, want %q", config.Addr, ":8080")
	}
	if config.Environment != "development" {
		t.Fatalf("Environment = %q, want %q", config.Environment, "development")
	}
	if config.DatabasePath != "gomeet.db" {
		t.Fatalf("DatabasePath = %q, want %q", config.DatabasePath, "gomeet.db")
	}
	if config.SMTPEnabled {
		t.Fatalf("SMTPEnabled = true, want false")
	}
	if config.PublicURL != "" {
		t.Fatalf("PublicURL = %q, want empty", config.PublicURL)
	}
	if config.SecureCookies {
		t.Fatalf("SecureCookies = true, want false")
	}
	if !config.HTTPSetupEnabled {
		t.Fatalf("HTTPSetupEnabled = false, want true")
	}
	if len(config.TrustedProxyCIDRs) != 0 {
		t.Fatalf("TrustedProxyCIDRs = %v, want empty", config.TrustedProxyCIDRs)
	}
	if config.PendingPaidBookingExpiryInterval != app.DefaultPendingPaidBookingExpiryInterval {
		t.Fatalf("PendingPaidBookingExpiryInterval = %v, want %v", config.PendingPaidBookingExpiryInterval, app.DefaultPendingPaidBookingExpiryInterval)
	}
	if config.EmailWorkerDisabled || config.EmailWorkerInterval != 30*time.Second || config.EmailWorkerBatchSize != 10 {
		t.Fatalf("email worker config = disabled:%t interval:%v batch:%d, want defaults", config.EmailWorkerDisabled, config.EmailWorkerInterval, config.EmailWorkerBatchSize)
	}
	if config.EmailDeliveryStaleTimeout != email.DefaultDeliveryStaleTimeout {
		t.Fatalf("EmailDeliveryStaleTimeout = %v, want %v", config.EmailDeliveryStaleTimeout, email.DefaultDeliveryStaleTimeout)
	}
	if config.CalendarFreshnessThreshold != 24*time.Hour {
		t.Fatalf("CalendarFreshnessThreshold = %v, want 24h", config.CalendarFreshnessThreshold)
	}
	if config.CalendarSyncInterval != app.DefaultCalendarSyncInterval {
		t.Fatalf("CalendarSyncInterval = %v, want %v", config.CalendarSyncInterval, app.DefaultCalendarSyncInterval)
	}
}

func TestConfigFromEnvUsesProductionSafeguardDefaults(t *testing.T) {
	setProductionConfigEnv(t)
	t.Setenv("GOMEET_HTTP_SETUP_ENABLED", "")
	t.Setenv("GOMEET_SMTP_REQUIRE_TLS", "")

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}
	if config.HTTPSetupEnabled {
		t.Fatalf("HTTPSetupEnabled = true, want false")
	}
	if !config.SMTP.RequireTLS {
		t.Fatalf("SMTP.RequireTLS = false, want true")
	}
}

func TestConfigFromEnvUsesOverrides(t *testing.T) {
	t.Setenv("GOMEET_ENV", "development")
	t.Setenv("GOMEET_ADDR", ":9090")
	t.Setenv("GOMEET_DB_PATH", "/tmp/gomeet-test.db")
	t.Setenv("GOMEET_PUBLIC_URL", " https://meet.example.com/ ")
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "30s")
	t.Setenv("GOMEET_EMAIL_WORKER_DISABLED", "true")
	t.Setenv("GOMEET_EMAIL_WORKER_INTERVAL", "5s")
	t.Setenv("GOMEET_EMAIL_WORKER_BATCH_SIZE", "25")
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "2m")
	t.Setenv("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", "6h")
	t.Setenv("GOMEET_CALENDAR_SYNC_INTERVAL", "10m")
	t.Setenv("GOMEET_SECURE_COOKIES", "true")
	t.Setenv("GOMEET_TRUSTED_PROXY_CIDRS", " 10.0.0.0/8, 2001:db8::/32 ")
	clearSMTPEnv(t)

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if config.Addr != ":9090" {
		t.Fatalf("Addr = %q, want %q", config.Addr, ":9090")
	}
	if config.DatabasePath != "/tmp/gomeet-test.db" {
		t.Fatalf("DatabasePath = %q, want %q", config.DatabasePath, "/tmp/gomeet-test.db")
	}
	if config.PublicURL != "https://meet.example.com" {
		t.Fatalf("PublicURL = %q, want %q", config.PublicURL, "https://meet.example.com")
	}
	if !config.SecureCookies {
		t.Fatalf("SecureCookies = false, want true")
	}
	wantTrustedProxyCIDRs := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32")}
	if len(config.TrustedProxyCIDRs) != len(wantTrustedProxyCIDRs) {
		t.Fatalf("TrustedProxyCIDRs = %v, want %v", config.TrustedProxyCIDRs, wantTrustedProxyCIDRs)
	}
	for i := range wantTrustedProxyCIDRs {
		if config.TrustedProxyCIDRs[i] != wantTrustedProxyCIDRs[i] {
			t.Fatalf("TrustedProxyCIDRs[%d] = %v, want %v", i, config.TrustedProxyCIDRs[i], wantTrustedProxyCIDRs[i])
		}
	}
	if config.PendingPaidBookingExpiryInterval != 30*time.Second {
		t.Fatalf("PendingPaidBookingExpiryInterval = %v, want 30s", config.PendingPaidBookingExpiryInterval)
	}
	if !config.EmailWorkerDisabled || config.EmailWorkerInterval != 5*time.Second || config.EmailWorkerBatchSize != 25 {
		t.Fatalf("email worker config = disabled:%t interval:%v batch:%d, want overrides", config.EmailWorkerDisabled, config.EmailWorkerInterval, config.EmailWorkerBatchSize)
	}
	if config.EmailDeliveryStaleTimeout != 2*time.Minute {
		t.Fatalf("EmailDeliveryStaleTimeout = %v, want 2m", config.EmailDeliveryStaleTimeout)
	}
	if config.CalendarFreshnessThreshold != 6*time.Hour {
		t.Fatalf("CalendarFreshnessThreshold = %v, want 6h", config.CalendarFreshnessThreshold)
	}
	if config.CalendarSyncInterval != 10*time.Minute {
		t.Fatalf("CalendarSyncInterval = %v, want 10m", config.CalendarSyncInterval)
	}
}

func TestConfigFromEnvValidatesEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to development", want: "development"},
		{name: "development", value: "development", want: "development"},
		{name: "production", value: "production", want: "production"},
		{name: "unknown", value: "staging", wantErr: true},
		{name: "wrong case", value: "Production", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setDevelopmentConfigEnv(t)
			t.Setenv("GOMEET_ENV", tt.value)
			if tt.value == "production" {
				setProductionConfigEnv(t)
			}

			config, err := configFromEnv()
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "GOMEET_ENV") {
					t.Fatalf("configFromEnv error = %v, want GOMEET_ENV error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("configFromEnv returned error: %v", err)
			}
			if config.Environment != tt.want {
				t.Fatalf("Environment = %q, want %q", config.Environment, tt.want)
			}
		})
	}
}

func TestConfigFromEnvParsesBooleansStrictly(t *testing.T) {
	tests := []struct {
		name     string
		variable string
		value    string
	}{
		{name: "secure cookies numeric", variable: "GOMEET_SECURE_COOKIES", value: "1"},
		{name: "secure cookies uppercase", variable: "GOMEET_SECURE_COOKIES", value: "TRUE"},
		{name: "worker disabled numeric", variable: "GOMEET_EMAIL_WORKER_DISABLED", value: "0"},
		{name: "worker disabled word", variable: "GOMEET_EMAIL_WORKER_DISABLED", value: "yes"},
		{name: "HTTP setup uppercase", variable: "GOMEET_HTTP_SETUP_ENABLED", value: "TRUE"},
		{name: "SMTP require TLS numeric", variable: "GOMEET_SMTP_REQUIRE_TLS", value: "1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setDevelopmentConfigEnv(t)
			t.Setenv(tt.variable, tt.value)

			_, err := configFromEnv()
			if err == nil || !strings.Contains(err.Error(), tt.variable) {
				t.Fatalf("configFromEnv error = %v, want %s boolean error", err, tt.variable)
			}
		})
	}
}

func TestConfigFromEnvRejectsNegativeIntervals(t *testing.T) {
	tests := []string{
		"GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL",
		"GOMEET_EMAIL_WORKER_INTERVAL",
		"GOMEET_CALENDAR_SYNC_INTERVAL",
	}

	for _, variable := range tests {
		t.Run(variable, func(t *testing.T) {
			setDevelopmentConfigEnv(t)
			t.Setenv(variable, "-1s")

			_, err := configFromEnv()
			if err == nil || !strings.Contains(err.Error(), variable) {
				t.Fatalf("configFromEnv error = %v, want %s negative interval error", err, variable)
			}
		})
	}
}

func TestConfigFromEnvBoundsEmailWorkerBatchSize(t *testing.T) {
	tests := []struct {
		value   string
		wantErr bool
	}{
		{value: "0", wantErr: true},
		{value: "1"},
		{value: "100"},
		{value: "101", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			setDevelopmentConfigEnv(t)
			t.Setenv("GOMEET_EMAIL_WORKER_BATCH_SIZE", tt.value)

			_, err := configFromEnv()
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "GOMEET_EMAIL_WORKER_BATCH_SIZE") {
					t.Fatalf("configFromEnv error = %v, want batch size error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("configFromEnv returned error: %v", err)
			}
		})
	}
}

func TestConfigFromEnvValidatesProductionRequirements(t *testing.T) {
	tests := []struct {
		name     string
		variable string
		value    string
	}{
		{name: "public URL required", variable: "GOMEET_PUBLIC_URL", value: ""},
		{name: "public URL must use HTTPS", variable: "GOMEET_PUBLIC_URL", value: "http://meet.example.com"},
		{name: "secure cookies required", variable: "GOMEET_SECURE_COOKIES", value: "false"},
		{name: "SMTP required", variable: "GOMEET_SMTP_HOST", value: ""},
		{name: "email worker required", variable: "GOMEET_EMAIL_WORKER_DISABLED", value: "true"},
		{name: "positive email worker interval required", variable: "GOMEET_EMAIL_WORKER_INTERVAL", value: "0s"},
		{name: "positive paid booking expiry required", variable: "GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", value: "0s"},
		{name: "positive calendar sync interval required", variable: "GOMEET_CALENDAR_SYNC_INTERVAL", value: "0s"},
		{name: "calendar sync interval bounded", variable: "GOMEET_CALENDAR_SYNC_INTERVAL", value: "25h"},
		{name: "trusted proxy required", variable: "GOMEET_TRUSTED_PROXY_CIDRS", value: ""},
		{name: "HTTP setup disabled", variable: "GOMEET_HTTP_SETUP_ENABLED", value: "true"},
		{name: "SMTP STARTTLS required", variable: "GOMEET_SMTP_REQUIRE_TLS", value: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setProductionConfigEnv(t)
			t.Setenv(tt.variable, tt.value)

			_, err := configFromEnv()
			if err == nil || !strings.Contains(err.Error(), tt.variable) {
				t.Fatalf("configFromEnv error = %v, want %s production requirement error", err, tt.variable)
			}
		})
	}
}

func TestConfigFromEnvRejectsInvalidTrustedProxyCIDR(t *testing.T) {
	setDevelopmentConfigEnv(t)
	t.Setenv("GOMEET_TRUSTED_PROXY_CIDRS", "10.0.0.0/8, not-a-cidr")

	_, err := configFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOMEET_TRUSTED_PROXY_CIDRS") {
		t.Fatalf("configFromEnv error = %v, want trusted proxy CIDR error", err)
	}
}

func TestConfigFromEnvRequiresConfiguredSMTPInProduction(t *testing.T) {
	setProductionConfigEnv(t)
	clearSMTPEnv(t)
	t.Setenv("GOMEET_ENV", "production")

	_, err := configFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOMEET_SMTP_HOST") {
		t.Fatalf("configFromEnv error = %v, want production SMTP error", err)
	}
}

func TestConfigFromEnvRejectsDisabledCalendarFreshnessThreshold(t *testing.T) {
	t.Setenv("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", "0s")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want disabled calendar freshness threshold error")
	}
	if !strings.Contains(err.Error(), "GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD") {
		t.Fatalf("error = %q, want calendar freshness threshold error", err.Error())
	}
}

func TestConfigFromEnvRejectsInvalidEmailWorkerBatchSize(t *testing.T) {
	t.Setenv("GOMEET_EMAIL_WORKER_BATCH_SIZE", "0")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid email worker batch size error")
	}
	if !strings.Contains(err.Error(), "GOMEET_EMAIL_WORKER_BATCH_SIZE") {
		t.Fatalf("error = %q, want batch size error", err.Error())
	}
}

func TestConfigFromEnvRejectsInvalidEmailDeliveryStaleTimeout(t *testing.T) {
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "soon")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid duration error")
	}
	if !strings.Contains(err.Error(), "GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT") {
		t.Fatalf("error = %q, want stale timeout error", err.Error())
	}
}

func TestConfigFromEnvRejectsDisabledEmailDeliveryStaleTimeout(t *testing.T) {
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "0s")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want disabled stale timeout error")
	}
	if !strings.Contains(err.Error(), "GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT") {
		t.Fatalf("error = %q, want stale timeout error", err.Error())
	}
}

func TestConfigFromEnvAllowsDisablingPendingPaidBookingExpiry(t *testing.T) {
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "0s")
	clearSMTPEnv(t)

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if config.PendingPaidBookingExpiryInterval != 0 {
		t.Fatalf("PendingPaidBookingExpiryInterval = %v, want 0", config.PendingPaidBookingExpiryInterval)
	}
}

func TestConfigFromEnvRejectsInvalidPendingPaidBookingExpiryInterval(t *testing.T) {
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "soon")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid duration error")
	}
	if !strings.Contains(err.Error(), "GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL") {
		t.Fatalf("error = %q, want expiry interval error", err.Error())
	}
}

func TestConfigFromEnvRejectsInvalidPublicURL(t *testing.T) {
	t.Setenv("GOMEET_PUBLIC_URL", "meet.example.com")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid public URL error")
	}
	if !strings.Contains(err.Error(), "GOMEET_PUBLIC_URL") {
		t.Fatalf("error = %q, want GOMEET_PUBLIC_URL error", err.Error())
	}
}

func TestConfigFromEnvRejectsNonHTTPPublicURL(t *testing.T) {
	t.Setenv("GOMEET_PUBLIC_URL", "ftp://meet.example.com")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid public URL scheme error")
	}
	if !strings.Contains(err.Error(), "http or https") {
		t.Fatalf("error = %q, want http or https error", err.Error())
	}
}

func TestConfigFromEnvRejectsHTTPSPublicURLWithDisabledSecureCookies(t *testing.T) {
	t.Setenv("GOMEET_PUBLIC_URL", "https://meet.example.com")
	t.Setenv("GOMEET_SECURE_COOKIES", "false")
	clearSMTPEnv(t)

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want secure cookies error")
	}
	if !strings.Contains(err.Error(), "GOMEET_SECURE_COOKIES") || !strings.Contains(err.Error(), "GOMEET_PUBLIC_URL") {
		t.Fatalf("error = %q, want secure cookies/public URL error", err.Error())
	}
}

func TestConfigFromEnvParsesSMTPConfig(t *testing.T) {
	t.Setenv("GOMEET_ENV", "development")
	t.Setenv("GOMEET_ADDR", "")
	t.Setenv("GOMEET_DB_PATH", "")
	t.Setenv("GOMEET_SECURE_COOKIES", "")
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
	t.Setenv("GOMEET_SMTP_PORT", "587")
	t.Setenv("GOMEET_SMTP_USERNAME", "user")
	t.Setenv("GOMEET_SMTP_PASSWORD", "secret")
	t.Setenv("GOMEET_SMTP_FROM", "GoMeet <noreply@example.com>")
	t.Setenv("GOMEET_SMTP_REQUIRE_TLS", "true")

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if !config.SMTPEnabled {
		t.Fatalf("SMTPEnabled = false, want true")
	}
	if config.SMTP.Host != "smtp.example.com" || config.SMTP.Port != 587 || config.SMTP.Username != "user" || config.SMTP.Password != "secret" || config.SMTP.From != "GoMeet <noreply@example.com>" || !config.SMTP.RequireTLS {
		t.Fatalf("SMTP config = %#v", config.SMTP)
	}
}

func TestConfigFromEnvDoesNotRequireSMTPTLSInDevelopmentByDefault(t *testing.T) {
	setDevelopmentConfigEnv(t)
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
	t.Setenv("GOMEET_SMTP_PORT", "1025")
	t.Setenv("GOMEET_SMTP_FROM", "noreply@example.com")
	t.Setenv("GOMEET_SMTP_REQUIRE_TLS", "")

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}
	if config.SMTP.RequireTLS {
		t.Fatalf("SMTP.RequireTLS = true, want false")
	}
}

func TestConfigFromEnvValidatesOptionalSMTPAuthenticationPair(t *testing.T) {
	tests := []struct {
		name     string
		username string
		password string
		wantErr  bool
	}{
		{name: "no authentication"},
		{name: "username and password", username: "user", password: "secret"},
		{name: "username only", username: "user", wantErr: true},
		{name: "password only", password: "secret", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setDevelopmentConfigEnv(t)
			t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
			t.Setenv("GOMEET_SMTP_PORT", "587")
			t.Setenv("GOMEET_SMTP_FROM", "noreply@example.com")
			t.Setenv("GOMEET_SMTP_USERNAME", tt.username)
			t.Setenv("GOMEET_SMTP_PASSWORD", tt.password)

			config, err := configFromEnv()
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "GOMEET_SMTP_USERNAME and GOMEET_SMTP_PASSWORD") {
					t.Fatalf("configFromEnv error = %v, want SMTP authentication pair error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("configFromEnv returned error: %v", err)
			}
			if !config.SMTPEnabled {
				t.Fatalf("SMTPEnabled = false, want true")
			}
		})
	}
}

func TestParsePublicURLRejectsNonOriginComponents(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "userinfo", value: "https://user:secret@meet.example.com"},
		{name: "path", value: "https://meet.example.com/bookings"},
		{name: "multiple root slashes", value: "https://meet.example.com//"},
		{name: "query", value: "https://meet.example.com?source=email"},
		{name: "empty query", value: "https://meet.example.com?"},
		{name: "fragment", value: "https://meet.example.com#top"},
		{name: "empty fragment", value: "https://meet.example.com#"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parsePublicURL(tt.value)
			if err == nil || !strings.Contains(err.Error(), "GOMEET_PUBLIC_URL") {
				t.Fatalf("parsePublicURL(%q) error = %v, want GOMEET_PUBLIC_URL error", tt.value, err)
			}
		})
	}
}

func TestParsePublicURLAcceptsRootOrigin(t *testing.T) {
	got, err := parsePublicURL(" https://meet.example.com/ ")
	if err != nil {
		t.Fatalf("parsePublicURL returned error: %v", err)
	}
	if got != "https://meet.example.com" {
		t.Fatalf("parsePublicURL = %q, want %q", got, "https://meet.example.com")
	}
}

func TestConfigFromEnvRejectsIncompleteSMTPConfig(t *testing.T) {
	clearSMTPEnv(t)
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want incomplete SMTP config error")
	}
	if !strings.Contains(err.Error(), "required when SMTP is configured") {
		t.Fatalf("error = %q, want incomplete SMTP config error", err.Error())
	}
}

func TestConfigFromEnvRejectsInvalidSMTPPort(t *testing.T) {
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
	t.Setenv("GOMEET_SMTP_PORT", "not-a-port")
	t.Setenv("GOMEET_SMTP_USERNAME", "user")
	t.Setenv("GOMEET_SMTP_PASSWORD", "secret")
	t.Setenv("GOMEET_SMTP_FROM", "noreply@example.com")

	_, err := configFromEnv()
	if err == nil {
		t.Fatalf("got nil error, want invalid SMTP port error")
	}
	if !strings.Contains(err.Error(), "parse GOMEET_SMTP_PORT") {
		t.Fatalf("error = %q, want invalid SMTP port error", err.Error())
	}
}

func TestEmailSenderUsesNoopByDefault(t *testing.T) {
	sender, err := emailSender(config{})
	if err != nil {
		t.Fatalf("emailSender returned error: %v", err)
	}
	if _, ok := sender.(email.NoopSender); !ok {
		t.Fatalf("sender type = %T, want email.NoopSender", sender)
	}
}

func TestEmailSenderUsesSMTPWhenEnabled(t *testing.T) {
	sender, err := emailSender(config{SMTPEnabled: true, SMTP: email.SMTPConfig{Host: "smtp.example.com", Port: 587, Username: "user", Password: "secret", From: "noreply@example.com"}})
	if err != nil {
		t.Fatalf("emailSender returned error: %v", err)
	}
	if _, ok := sender.(*email.SMTPSender); !ok {
		t.Fatalf("sender type = %T, want *email.SMTPSender", sender)
	}
}

func TestNewHTTPServerSetsTimeouts(t *testing.T) {
	server := newHTTPServer(config{Addr: ":9090"}, http.NewServeMux())

	if server.Addr != ":9090" {
		t.Fatalf("Addr = %q, want %q", server.Addr, ":9090")
	}
	if server.ReadHeaderTimeout != 5*time.Second {
		t.Fatalf("ReadHeaderTimeout = %v, want %v", server.ReadHeaderTimeout, 5*time.Second)
	}
	if server.ReadTimeout != 10*time.Second {
		t.Fatalf("ReadTimeout = %v, want %v", server.ReadTimeout, 10*time.Second)
	}
	if server.WriteTimeout != 30*time.Second {
		t.Fatalf("WriteTimeout = %v, want %v", server.WriteTimeout, 30*time.Second)
	}
	if server.IdleTimeout != 60*time.Second {
		t.Fatalf("IdleTimeout = %v, want %v", server.IdleTimeout, 60*time.Second)
	}
}

func TestSQLiteDSNConfiguresFileDatabase(t *testing.T) {
	dsn := sqliteDSN("gomeet.db")

	for _, want := range []string{"_foreign_keys=on", "_busy_timeout=5000", "_journal_mode=WAL"} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("dsn = %q, want %s", dsn, want)
		}
	}
}

func TestSQLiteDSNSkipsWALForMemoryDatabase(t *testing.T) {
	dsn := sqliteDSN(":memory:")

	if strings.Contains(dsn, "_journal_mode=WAL") {
		t.Fatalf("dsn = %q, want no WAL for in-memory database", dsn)
	}
	if !strings.Contains(dsn, "_foreign_keys=on") || !strings.Contains(dsn, "_busy_timeout=5000") {
		t.Fatalf("dsn = %q, want foreign keys and busy timeout", dsn)
	}
}

func TestSQLiteDSNSkipsWALForReadOnlyDatabase(t *testing.T) {
	dsn := sqliteDSN("file:gomeet.db?mode=ro")

	if strings.Contains(dsn, "_journal_mode=WAL") {
		t.Fatalf("dsn = %q, want no WAL for read-only database", dsn)
	}
}

func TestOpenSQLiteDatabaseAppliesPragmasAndPoolLimits(t *testing.T) {
	db, err := openSQLiteDatabase(filepath.Join(t.TempDir(), "gomeet.db"))
	if err != nil {
		t.Fatalf("openSQLiteDatabase returned error: %v", err)
	}
	defer db.Close()

	if got := db.Stats().MaxOpenConnections; got != 5 {
		t.Fatalf("MaxOpenConnections = %d, want 5", got)
	}

	var foreignKeys int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	var busyTimeout int
	if err := db.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busyTimeout)
	}

	var journalMode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
}

func TestServeHTTPShutsDownWhenContextIsCancelled(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	server := newHTTPServer(config{}, http.NewServeMux())
	errs := make(chan error, 1)
	go func() {
		errs <- serveHTTP(ctx, server, listener)
	}()

	cancel()

	select {
	case err := <-errs:
		if err != nil {
			t.Fatalf("serveHTTP returned error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("serveHTTP did not return after context cancellation")
	}
}

func clearSMTPEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GOMEET_ENV", "development")
	t.Setenv("GOMEET_SMTP_HOST", "")
	t.Setenv("GOMEET_SMTP_PORT", "")
	t.Setenv("GOMEET_SMTP_USERNAME", "")
	t.Setenv("GOMEET_SMTP_PASSWORD", "")
	t.Setenv("GOMEET_SMTP_FROM", "")
	t.Setenv("GOMEET_SMTP_REQUIRE_TLS", "")
}

func setDevelopmentConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"GOMEET_OIDC_ENABLED", "GOMEET_MCP_ENABLED", "GOMEET_MCP_ADMIN", "GOMEET_MCP_OAUTH", "GOMEET_MCP_TOKEN", "GOMEET_MCP_HOST_EMAIL", "GOMEET_MCP_PAGE", "GOMEET_MCP_WRITE"} {
		t.Setenv(key, "")
	}
	t.Setenv("GOMEET_ENV", "development")
	t.Setenv("GOMEET_PUBLIC_URL", "")
	t.Setenv("GOMEET_SECURE_COOKIES", "false")
	t.Setenv("GOMEET_HTTP_SETUP_ENABLED", "")
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "1m")
	t.Setenv("GOMEET_EMAIL_WORKER_DISABLED", "false")
	t.Setenv("GOMEET_EMAIL_WORKER_INTERVAL", "30s")
	t.Setenv("GOMEET_EMAIL_WORKER_BATCH_SIZE", "10")
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "15m")
	t.Setenv("GOMEET_CALENDAR_SYNC_INTERVAL", "15m")
	t.Setenv("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", "24h")
	t.Setenv("GOMEET_TRUSTED_PROXY_CIDRS", "")
	clearSMTPEnv(t)
}

func setProductionConfigEnv(t *testing.T) {
	t.Helper()
	setDevelopmentConfigEnv(t)
	t.Setenv("GOMEET_ENV", "production")
	t.Setenv("GOMEET_PUBLIC_URL", "https://meet.example.com")
	t.Setenv("GOMEET_SECURE_COOKIES", "true")
	t.Setenv("GOMEET_TRUSTED_PROXY_CIDRS", "127.0.0.1/32")
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
	t.Setenv("GOMEET_SMTP_PORT", "587")
	t.Setenv("GOMEET_SMTP_FROM", "noreply@example.com")
	t.Setenv("GOMEET_HTTP_SETUP_ENABLED", "false")
	t.Setenv("GOMEET_SMTP_REQUIRE_TLS", "true")
}

func TestDelegatedMCPConfig(t *testing.T) {
	setProductionConfigEnv(t)
	t.Setenv("GOMEET_MCP_ENABLED", "true")
	t.Setenv("GOMEET_MCP_ADMIN", "true")
	if _, err := configFromEnv(); err == nil || !strings.Contains(err.Error(), "GOMEET_MCP_OAUTH") {
		t.Fatal("admin requires OAuth", err)
	}
	t.Setenv("GOMEET_MCP_OAUTH", "true")
	if _, err := configFromEnv(); err == nil || !strings.Contains(err.Error(), "GOMEET_OIDC_ENABLED") {
		t.Fatal("OAuth requires provider", err)
	}
	t.Setenv("GOMEET_OIDC_ENABLED", "true")
	t.Setenv("GOMEET_OIDC_ISSUER", "http://id.example.com")
	t.Setenv("GOMEET_OIDC_CLIENT_ID", "web")
	t.Setenv("GOMEET_OIDC_CLIENT_SECRET", "secret")
	if _, err := configFromEnv(); err == nil || !strings.Contains(err.Error(), "GOMEET_OIDC_ISSUER") {
		t.Fatal("issuer must use HTTPS", err)
	}
	t.Setenv("GOMEET_OIDC_ISSUER", "https://id.example.com")
	cfg, err := configFromEnv()
	if err != nil || !cfg.MCP.Admin || !cfg.MCP.OAuth || !cfg.OIDC.Enabled || cfg.MCP.Write {
		t.Fatal("delegated configuration", err)
	}
	t.Setenv("GOMEET_MCP_TOKEN", strings.Repeat("a", 64))
	if _, err := configFromEnv(); err == nil {
		t.Fatal("accepted static token in delegated mode")
	}
}

func TestMCPRequiresScopedToken(t *testing.T) {
	setDevelopmentConfigEnv(t)
	t.Setenv("GOMEET_MCP_ENABLED", "true")
	t.Setenv("GOMEET_MCP_TOKEN", "short")
	t.Setenv("GOMEET_MCP_HOST_EMAIL", "")
	t.Setenv("GOMEET_MCP_PAGE", "sales")
	t.Setenv("GOMEET_MCP_WRITE", "")
	if _, err := configFromEnv(); err == nil || !strings.Contains(err.Error(), "GOMEET_MCP_TOKEN") {
		t.Fatalf("weak token: %v", err)
	}
	t.Setenv("GOMEET_MCP_TOKEN", strings.Repeat("a", 64))
	if _, err := configFromEnv(); err == nil || !strings.Contains(err.Error(), "GOMEET_MCP_HOST_EMAIL") {
		t.Fatalf("missing host: %v", err)
	}
	t.Setenv("GOMEET_MCP_HOST_EMAIL", "host@example.com")
	cfg, err := configFromEnv()
	if err != nil || !cfg.MCP.Enabled || cfg.MCP.Write || cfg.MCP.Page != "sales" {
		t.Fatalf("expected read-only MCP for sales: %v", err)
	}
}

func TestConfigFromEnvReadsGoogleCalendarCredentials(t *testing.T) {
	setProductionConfigEnv(t)
	t.Setenv("GOMEET_GOOGLE_CLIENT_ID", "client-1")
	t.Setenv("GOMEET_GOOGLE_CLIENT_SECRET", "secret-1")

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if !config.GoogleOAuth.Configured() || config.GoogleOAuth.ClientID != "client-1" {
		t.Fatalf("GoogleOAuth = %+v", config.GoogleOAuth)
	}
}

func TestConfigFromEnvRequiresGoogleCredentialsTogether(t *testing.T) {
	setProductionConfigEnv(t)
	t.Setenv("GOMEET_GOOGLE_CLIENT_ID", "client-1")
	t.Setenv("GOMEET_GOOGLE_CLIENT_SECRET", "")

	_, err := configFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOMEET_GOOGLE_CLIENT_SECRET") {
		t.Fatalf("configFromEnv error = %v, want google credentials error", err)
	}
}
