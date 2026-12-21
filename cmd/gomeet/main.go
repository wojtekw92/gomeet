package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gomeet/internal/app"
	"gomeet/internal/auth"
	"gomeet/internal/calendar"
	"gomeet/internal/calendarwrite"
	"gomeet/internal/email"
	"gomeet/internal/google"
	"gomeet/internal/httpapi"
	"gomeet/internal/sqlite"

	_ "github.com/mattn/go-sqlite3"
)

var (
	version = "development"
	commit  = "unknown"
)

const (
	developmentEnvironment  = "development"
	productionEnvironment   = "production"
	maxEmailWorkerBatchSize = 100
	minPasswordLength       = 8
)

type config struct {
	OIDC                             httpapi.OIDCConfig
	MCP                              httpapi.MCPConfig
	Environment                      string
	Addr                             string
	DatabasePath                     string
	SMTP                             email.SMTPConfig
	SMTPEnabled                      bool
	HTTPSetupEnabled                 bool
	PublicURL                        string
	SecureCookies                    bool
	PendingPaidBookingExpiryInterval time.Duration
	EmailWorkerDisabled              bool
	EmailWorkerInterval              time.Duration
	EmailWorkerBatchSize             int
	EmailDeliveryStaleTimeout        time.Duration
	CalendarSyncInterval             time.Duration
	CalendarFreshnessThreshold       time.Duration
	TrustedProxyCIDRs                []netip.Prefix
	GoogleOAuth                      google.OAuthConfig
}

func main() {
	if runImmediateCommand(os.Args[1:], os.Stdout) {
		return
	}

	config, err := configFromEnv()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := openSQLiteDatabase(config.DatabasePath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "bootstrap-admin":
			if err := runBootstrapAdmin(db, os.Args[2:]); err != nil {
				log.Fatalf("bootstrap admin: %v", err)
			}
			return
		case "reset-password":
			if err := runResetPassword(db, os.Args[2:]); err != nil {
				log.Fatalf("reset password: %v", err)
			}
			return
		}
	}

	sender, err := emailSender(config)
	if err != nil {
		log.Fatalf("create email sender: %v", err)
	}
	emailWorkerDisabled := shouldDisableEmailWorker(config)
	repo := sqlite.NewBookingRepository(db)
	repo.EmailDeliveryStaleTimeout = config.EmailDeliveryStaleTimeout
	status := &workerStatus{}
	handler, err := app.NewHandlerWithConfig(db, app.Config{
		OIDC:                             config.OIDC,
		MCP:                              config.MCP,
		EmailSender:                      sender,
		PublicURL:                        config.PublicURL,
		SecureCookies:                    config.SecureCookies,
		SMTPConfigured:                   config.SMTPEnabled,
		HTTPSetupEnabled:                 config.HTTPSetupEnabled,
		Version:                          buildVersion(),
		EmailWorkerDisabled:              emailWorkerDisabled,
		EmailWorkerInterval:              config.EmailWorkerInterval,
		EmailWorkerBatchSize:             config.EmailWorkerBatchSize,
		EmailDeliveryStaleTimeout:        config.EmailDeliveryStaleTimeout,
		EmailWorkerLastRun:               status.lastEmailRun,
		PendingPaidBookingExpiryInterval: config.PendingPaidBookingExpiryInterval,
		PendingPaidBookingExpiryLastRun:  status.lastExpiryRun,
		CalendarSyncInterval:             config.CalendarSyncInterval,
		CalendarSyncLastRun:              status.lastCalendarRun,
		CalendarFreshnessThreshold:       config.CalendarFreshnessThreshold,
		TrustedProxyCIDRs:                config.TrustedProxyCIDRs,
		GoogleOAuth:                      config.GoogleOAuth,
	})
	if err != nil {
		log.Fatalf("create handler: %v", err)
	}

	server := newHTTPServer(config, handler)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	expiryDone := app.StartPendingPaidBookingExpiryWithStatus(ctx, repo, config.PendingPaidBookingExpiryInterval, status.recordExpiryRun)
	config.EmailWorkerDisabled = emailWorkerDisabled
	emailWorkerDone := startEmailWorker(ctx, email.NewProcessor(sender, repo), config, status.recordEmailRun)
	calendarHTTPClient := &http.Client{Timeout: 10 * time.Second}
	calendarWorkerDone := app.StartCalendarSync(ctx, repo, calendar.SourceClient{
		ICal:   calendar.ICalFetcher{Client: calendarHTTPClient},
		CalDAV: calendar.CalDAVFetcher{Client: calendarHTTPClient},
	}, config.CalendarSyncInterval, status.recordCalendarRun)
	var googleWriter app.CalendarWriter
	if config.GoogleOAuth.Configured() {
		googleWriter = google.Writer{Repo: repo, OAuth: config.GoogleOAuth, PublicURL: config.PublicURL}
	}
	googleWriterDone := app.StartCalendarWriter(ctx, "google", googleWriter, calendarwrite.Interval)
	caldavWriterDone := app.StartCalendarWriter(ctx, "caldav", calendar.CalDAVWriter{
		Repo:      repo,
		Client:    calendar.CalDAVClient{Client: calendarHTTPClient},
		PublicURL: config.PublicURL,
	}, calendarwrite.Interval)

	log.Printf("listening on %s", config.Addr)
	err = runHTTPServer(ctx, server)
	stop()
	<-expiryDone
	<-emailWorkerDone
	<-calendarWorkerDone
	<-googleWriterDone
	<-caldavWriterDone
	if err != nil {
		log.Fatalf("serve http: %v", err)
	}
}

func runImmediateCommand(args []string, output io.Writer) bool {
	if len(args) != 1 || args[0] != "version" {
		return false
	}

	fmt.Fprintln(output, buildVersion())
	return true
}

func buildVersion() string {
	return fmt.Sprintf("%s (%s)", version, commit)
}

func shouldDisableEmailWorker(config config) bool {
	return config.EmailWorkerDisabled || !config.SMTPEnabled
}

type workerStatus struct {
	mu          sync.RWMutex
	emailRun    time.Time
	expiryRun   time.Time
	calendarRun time.Time
}

func (s *workerStatus) recordEmailRun(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emailRun = t.UTC()
}

func (s *workerStatus) lastEmailRun() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.emailRun
}

func (s *workerStatus) recordExpiryRun(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expiryRun = t.UTC()
}

func (s *workerStatus) lastExpiryRun() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.expiryRun
}

func (s *workerStatus) recordCalendarRun(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calendarRun = t.UTC()
}

func (s *workerStatus) lastCalendarRun() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.calendarRun
}

func startEmailWorker(ctx context.Context, processor email.Processor, config config, recordRun func(time.Time)) <-chan struct{} {
	done := make(chan struct{})
	if config.EmailWorkerDisabled || config.EmailWorkerInterval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		ticker := time.NewTicker(config.EmailWorkerInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				now = now.UTC()
				if recordRun != nil {
					recordRun(now)
				}
				processed, err := processor.Process(ctx, now, config.EmailWorkerBatchSize)
				if err != nil {
					log.Printf("email worker processed=%d error=%v", processed, err)
					continue
				}
				if processed > 0 {
					log.Printf("email worker processed=%d", processed)
				}
			}
		}
	}()

	return done
}

func runBootstrapAdmin(db *sql.DB, args []string) error {
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return fmt.Errorf("missing value for %s", args[i])
		}
		switch args[i] {
		case "-email", "-name", "-password":
			values[args[i]] = args[i+1]
			i++
		default:
			return fmt.Errorf("unknown argument %s", args[i])
		}
	}
	if values["-email"] == "" || values["-name"] == "" || values["-password"] == "" {
		return fmt.Errorf("usage: gomeet bootstrap-admin -email EMAIL -name NAME -password PASSWORD")
	}
	if len(values["-password"]) < minPasswordLength {
		return fmt.Errorf("password must be at least %d characters", minPasswordLength)
	}
	if err := sqlite.Migrate(db); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	hash, err := auth.HashPassword(values["-password"])
	if err != nil {
		return err
	}
	if _, err := sqlite.NewBookingRepository(db).BootstrapAdmin(values["-email"], values["-name"], hash); err != nil {
		return err
	}
	fmt.Printf("created admin %s\n", values["-email"])
	return nil
}

func runResetPassword(db *sql.DB, args []string) error {
	values := map[string]string{}
	for i := 0; i < len(args); i++ {
		if i+1 >= len(args) {
			return fmt.Errorf("missing value for %s", args[i])
		}
		switch args[i] {
		case "-email", "-password":
			values[args[i]] = args[i+1]
			i++
		default:
			return fmt.Errorf("unknown argument %s", args[i])
		}
	}
	if values["-email"] == "" || values["-password"] == "" {
		return fmt.Errorf("usage: gomeet reset-password -email EMAIL -password PASSWORD")
	}
	if len(values["-password"]) < minPasswordLength {
		return fmt.Errorf("password must be at least %d characters", minPasswordLength)
	}
	if err := sqlite.Migrate(db); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	hash, err := auth.HashPassword(values["-password"])
	if err != nil {
		return err
	}
	if err := sqlite.NewBookingRepository(db).ResetPassword(values["-email"], hash); err != nil {
		return err
	}
	fmt.Printf("password reset for %s\n", values["-email"])
	return nil
}

func runHTTPServer(ctx context.Context, server *http.Server) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	return serveHTTP(ctx, server, listener)
}

func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener) error {
	errs := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errs <- err
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		return <-errs
	}
}

func newHTTPServer(config config, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              config.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func openSQLiteDatabase(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", sqliteDSN(path))
	if err != nil {
		return nil, err
	}
	configureSQLitePool(db)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

func configureSQLitePool(db *sql.DB) {
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(0)
}

func sqliteDSN(path string) string {
	dsn := strings.TrimSpace(path)
	params := []string{
		"_foreign_keys=on",
		"_busy_timeout=5000",
	}
	if sqliteWALSafe(dsn) {
		params = append(params, "_journal_mode=WAL")
	}

	for _, param := range params {
		name := param
		if i := strings.IndexByte(param, '='); i >= 0 {
			name = param[:i]
		}
		if sqliteDSNHasParam(dsn, name) {
			continue
		}
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + param
	}

	return dsn
}

func sqliteWALSafe(dsn string) bool {
	lower := strings.ToLower(dsn)
	if lower == ":memory:" || strings.HasPrefix(lower, "file::memory:") {
		return false
	}
	mode := strings.ToLower(sqliteDSNParamValue(dsn, "mode"))
	if mode == "memory" || mode == "ro" {
		return false
	}
	return sqliteDSNParamValue(dsn, "immutable") != "1"
}

func sqliteDSNHasParam(dsn, name string) bool {
	return sqliteDSNParamValue(dsn, name) != ""
}

func sqliteDSNParamValue(dsn, name string) string {
	queryStart := strings.IndexByte(dsn, '?')
	if queryStart < 0 {
		return ""
	}
	name = strings.ToLower(name)
	for _, part := range strings.Split(dsn[queryStart+1:], "&") {
		key := part
		value := ""
		if i := strings.IndexByte(part, '='); i >= 0 {
			key = part[:i]
			value = part[i+1:]
		}
		if strings.ToLower(key) == name {
			return value
		}
	}

	return ""
}

func configFromEnv() (config, error) {
	environment := strings.TrimSpace(envOrDefault("GOMEET_ENV", developmentEnvironment))
	if environment != developmentEnvironment && environment != productionEnvironment {
		return config{}, fmt.Errorf("GOMEET_ENV must be development or production")
	}

	publicURL, err := parsePublicURL(os.Getenv("GOMEET_PUBLIC_URL"))
	if err != nil {
		return config{}, err
	}
	secureCookies, err := boolEnvOrDefault("GOMEET_SECURE_COOKIES", false)
	if err != nil {
		return config{}, err
	}
	httpSetupEnabled, err := boolEnvOrDefault("GOMEET_HTTP_SETUP_ENABLED", environment == developmentEnvironment)
	if err != nil {
		return config{}, err
	}
	smtpRequireTLS, err := boolEnvOrDefault("GOMEET_SMTP_REQUIRE_TLS", environment == productionEnvironment)
	if err != nil {
		return config{}, err
	}
	emailWorkerDisabled, err := boolEnvOrDefault("GOMEET_EMAIL_WORKER_DISABLED", false)
	if err != nil {
		return config{}, err
	}

	expiryInterval, err := durationEnvOrDefault("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL", app.DefaultPendingPaidBookingExpiryInterval)
	if err != nil {
		return config{}, err
	}
	emailWorkerInterval, err := durationEnvOrDefault("GOMEET_EMAIL_WORKER_INTERVAL", 30*time.Second)
	if err != nil {
		return config{}, err
	}
	emailWorkerBatchSize, err := intEnvOrDefault("GOMEET_EMAIL_WORKER_BATCH_SIZE", 10)
	if err != nil {
		return config{}, err
	}
	emailDeliveryStaleTimeout, err := durationEnvOrDefault("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT", email.DefaultDeliveryStaleTimeout)
	if err != nil {
		return config{}, err
	}
	calendarFreshnessThreshold, err := durationEnvOrDefault("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD", 24*time.Hour)
	if err != nil {
		return config{}, err
	}
	calendarSyncInterval, err := durationEnvOrDefault("GOMEET_CALENDAR_SYNC_INTERVAL", app.DefaultCalendarSyncInterval)
	if err != nil {
		return config{}, err
	}
	trustedProxyCIDRs, err := parseTrustedProxyCIDRs(os.Getenv("GOMEET_TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return config{}, err
	}
	if expiryInterval < 0 {
		return config{}, fmt.Errorf("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL must not be negative")
	}
	if emailWorkerInterval < 0 {
		return config{}, fmt.Errorf("GOMEET_EMAIL_WORKER_INTERVAL must not be negative")
	}
	if emailWorkerBatchSize <= 0 || emailWorkerBatchSize > maxEmailWorkerBatchSize {
		return config{}, fmt.Errorf("GOMEET_EMAIL_WORKER_BATCH_SIZE must be between 1 and %d", maxEmailWorkerBatchSize)
	}
	if emailDeliveryStaleTimeout <= 0 {
		return config{}, fmt.Errorf("GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT must be greater than 0")
	}
	if calendarFreshnessThreshold <= 0 {
		return config{}, fmt.Errorf("GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD must be greater than 0")
	}
	if calendarSyncInterval < 0 {
		return config{}, fmt.Errorf("GOMEET_CALENDAR_SYNC_INTERVAL must not be negative")
	}

	config := config{
		Environment:                      environment,
		Addr:                             envOrDefault("GOMEET_ADDR", ":8080"),
		DatabasePath:                     envOrDefault("GOMEET_DB_PATH", "gomeet.db"),
		PublicURL:                        publicURL,
		SecureCookies:                    secureCookies,
		HTTPSetupEnabled:                 httpSetupEnabled,
		PendingPaidBookingExpiryInterval: expiryInterval,
		EmailWorkerDisabled:              emailWorkerDisabled,
		EmailWorkerInterval:              emailWorkerInterval,
		EmailWorkerBatchSize:             emailWorkerBatchSize,
		EmailDeliveryStaleTimeout:        emailDeliveryStaleTimeout,
		CalendarSyncInterval:             calendarSyncInterval,
		CalendarFreshnessThreshold:       calendarFreshnessThreshold,
		TrustedProxyCIDRs:                trustedProxyCIDRs,
	}
	config.OIDC.Enabled, err = boolEnvOrDefault("GOMEET_OIDC_ENABLED", false)
	if err != nil {
		return config, err
	}
	config.OIDC.Issuer = strings.TrimSpace(os.Getenv("GOMEET_OIDC_ISSUER"))
	config.OIDC.ClientID = strings.TrimSpace(os.Getenv("GOMEET_OIDC_CLIENT_ID"))
	config.OIDC.ClientSecret = os.Getenv("GOMEET_OIDC_CLIENT_SECRET")
	if err := config.OIDC.Validate(config.PublicURL); err != nil {
		return config, err
	}
	if config.OIDC.Enabled && environment == productionEnvironment && !strings.HasPrefix(config.OIDC.Issuer, "https://") {
		return config, fmt.Errorf("GOMEET_OIDC_ISSUER must use HTTPS in production")
	}
	config.MCP.OAuth, err = boolEnvOrDefault("GOMEET_MCP_OAUTH", false)
	if err != nil {
		return config, err
	}
	config.MCP.Admin, err = boolEnvOrDefault("GOMEET_MCP_ADMIN", false)
	if err != nil {
		return config, err
	}
	config.MCP.Enabled, err = boolEnvOrDefault("GOMEET_MCP_ENABLED", false)
	if err != nil {
		return config, err
	}
	config.MCP.Write, err = boolEnvOrDefault("GOMEET_MCP_WRITE", false)
	if err != nil {
		return config, err
	}
	config.MCP.Token = os.Getenv("GOMEET_MCP_TOKEN")
	config.MCP.HostEmail = strings.TrimSpace(os.Getenv("GOMEET_MCP_HOST_EMAIL"))
	config.MCP.Page = strings.TrimSpace(envOrDefault("GOMEET_MCP_PAGE", "default"))
	if err := config.MCP.Validate(config.OIDC.Enabled); err != nil {
		return config, err
	}
	config.GoogleOAuth = google.OAuthConfig{
		ClientID:     strings.TrimSpace(os.Getenv("GOMEET_GOOGLE_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("GOMEET_GOOGLE_CLIENT_SECRET")),
	}
	if (config.GoogleOAuth.ClientID == "") != (config.GoogleOAuth.ClientSecret == "") {
		return config, fmt.Errorf("GOMEET_GOOGLE_CLIENT_ID and GOMEET_GOOGLE_CLIENT_SECRET must be supplied together")
	}
	if strings.HasPrefix(config.PublicURL, "https://") && !config.SecureCookies {
		return config, fmt.Errorf("GOMEET_SECURE_COOKIES must be true when GOMEET_PUBLIC_URL uses https")
	}

	smtpValues := map[string]string{
		"GOMEET_SMTP_HOST":     os.Getenv("GOMEET_SMTP_HOST"),
		"GOMEET_SMTP_PORT":     os.Getenv("GOMEET_SMTP_PORT"),
		"GOMEET_SMTP_USERNAME": os.Getenv("GOMEET_SMTP_USERNAME"),
		"GOMEET_SMTP_PASSWORD": os.Getenv("GOMEET_SMTP_PASSWORD"),
		"GOMEET_SMTP_FROM":     os.Getenv("GOMEET_SMTP_FROM"),
	}
	if anySet(smtpValues) {
		for _, name := range []string{"GOMEET_SMTP_HOST", "GOMEET_SMTP_PORT", "GOMEET_SMTP_FROM"} {
			if strings.TrimSpace(smtpValues[name]) == "" {
				return config, fmt.Errorf("%s is required when SMTP is configured", name)
			}
		}
		if (smtpValues["GOMEET_SMTP_USERNAME"] == "") != (smtpValues["GOMEET_SMTP_PASSWORD"] == "") {
			return config, fmt.Errorf("GOMEET_SMTP_USERNAME and GOMEET_SMTP_PASSWORD must be supplied together")
		}

		port, err := strconv.Atoi(strings.TrimSpace(smtpValues["GOMEET_SMTP_PORT"]))
		if err != nil {
			return config, fmt.Errorf("parse GOMEET_SMTP_PORT: %w", err)
		}
		config.SMTP = email.SMTPConfig{
			Host:       smtpValues["GOMEET_SMTP_HOST"],
			Port:       port,
			Username:   smtpValues["GOMEET_SMTP_USERNAME"],
			Password:   smtpValues["GOMEET_SMTP_PASSWORD"],
			From:       smtpValues["GOMEET_SMTP_FROM"],
			RequireTLS: smtpRequireTLS,
		}
		if err := config.SMTP.Validate(); err != nil {
			return config, err
		}
		config.SMTPEnabled = true
	}

	if config.Environment == productionEnvironment {
		if !strings.HasPrefix(config.PublicURL, "https://") {
			return config, fmt.Errorf("GOMEET_PUBLIC_URL must be configured with HTTPS in production")
		}
		if !config.SecureCookies {
			return config, fmt.Errorf("GOMEET_SECURE_COOKIES must be true in production")
		}
		if config.HTTPSetupEnabled {
			return config, fmt.Errorf("GOMEET_HTTP_SETUP_ENABLED must be false in production")
		}
		if !config.SMTPEnabled {
			return config, fmt.Errorf("GOMEET_SMTP_HOST, GOMEET_SMTP_PORT, and GOMEET_SMTP_FROM are required in production")
		}
		if !config.SMTP.RequireTLS {
			return config, fmt.Errorf("GOMEET_SMTP_REQUIRE_TLS must be true in production")
		}
		if config.EmailWorkerDisabled {
			return config, fmt.Errorf("GOMEET_EMAIL_WORKER_DISABLED must be false in production")
		}
		if config.EmailWorkerInterval <= 0 {
			return config, fmt.Errorf("GOMEET_EMAIL_WORKER_INTERVAL must be greater than 0 in production")
		}
		if config.PendingPaidBookingExpiryInterval <= 0 {
			return config, fmt.Errorf("GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL must be greater than 0 in production")
		}
		if config.CalendarSyncInterval <= 0 {
			return config, fmt.Errorf("GOMEET_CALENDAR_SYNC_INTERVAL must be greater than 0 in production")
		}
		if config.CalendarSyncInterval > 24*time.Hour {
			return config, fmt.Errorf("GOMEET_CALENDAR_SYNC_INTERVAL must not exceed 24h in production")
		}
		if len(config.TrustedProxyCIDRs) == 0 {
			return config, fmt.Errorf("GOMEET_TRUSTED_PROXY_CIDRS must include at least one CIDR in production")
		}
	}

	return config, nil
}

func parseTrustedProxyCIDRs(value string) ([]netip.Prefix, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	parts := strings.Split(value, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("parse GOMEET_TRUSTED_PROXY_CIDRS entry %q: %w", part, err)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func parsePublicURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("GOMEET_PUBLIC_URL must be an absolute HTTP or HTTPS URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("GOMEET_PUBLIC_URL must use http or https")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("GOMEET_PUBLIC_URL must not include userinfo")
	}
	if path := parsed.EscapedPath(); path != "" && path != "/" {
		return "", fmt.Errorf("GOMEET_PUBLIC_URL must not include a non-root path")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.Contains(value, "#") {
		return "", fmt.Errorf("GOMEET_PUBLIC_URL must not include query or fragment")
	}

	return strings.TrimSuffix(value, "/"), nil
}

func emailSender(config config) (email.Sender, error) {
	if !config.SMTPEnabled {
		return email.NoopSender{}, nil
	}

	return email.NewSMTPSender(config.SMTP)
}

func anySet(values map[string]string) bool {
	for _, value := range values {
		if value != "" {
			return true
		}
	}

	return false
}

func envOrDefault(name, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}

	return value
}

func boolEnvOrDefault(name string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", name)
	}
}

func durationEnvOrDefault(name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", name, err)
	}

	return duration, nil
}

func intEnvOrDefault(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", name, err)
	}

	return parsed, nil
}
