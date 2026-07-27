package main

import (
	"context"
	"net"
	"net/http"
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
	t.Setenv("GOMEET_ADDR", "")
	t.Setenv("GOMEET_DB_PATH", "")
	t.Setenv("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", "")
	t.Setenv("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", "")
	t.Setenv("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", "")
	t.Setenv("GOMEET_CALENDAR_SYNC_INTERVAL", "")
	t.Setenv("GOMEET_SECURE_COOKIES", "")
	clearSMTPEnv(t)

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if config.Addr != ":8080" {
		t.Fatalf("Addr = %q, want %q", config.Addr, ":8080")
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

func TestConfigFromEnvUsesOverrides(t *testing.T) {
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
	t.Setenv("GOMEET_ADDR", "")
	t.Setenv("GOMEET_DB_PATH", "")
	t.Setenv("GOMEET_SECURE_COOKIES", "")
	t.Setenv("GOMEET_SMTP_HOST", "smtp.example.com")
	t.Setenv("GOMEET_SMTP_PORT", "587")
	t.Setenv("GOMEET_SMTP_USERNAME", "user")
	t.Setenv("GOMEET_SMTP_PASSWORD", "secret")
	t.Setenv("GOMEET_SMTP_FROM", "GoMeet <noreply@example.com>")

	config, err := configFromEnv()
	if err != nil {
		t.Fatalf("configFromEnv returned error: %v", err)
	}

	if !config.SMTPEnabled {
		t.Fatalf("SMTPEnabled = false, want true")
	}
	if config.SMTP.Host != "smtp.example.com" || config.SMTP.Port != 587 || config.SMTP.Username != "user" || config.SMTP.Password != "secret" || config.SMTP.From != "GoMeet <noreply@example.com>" {
		t.Fatalf("SMTP config = %#v", config.SMTP)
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
	t.Setenv("GOMEET_SMTP_HOST", "")
	t.Setenv("GOMEET_SMTP_PORT", "")
	t.Setenv("GOMEET_SMTP_USERNAME", "")
	t.Setenv("GOMEET_SMTP_PASSWORD", "")
	t.Setenv("GOMEET_SMTP_FROM", "")
}
