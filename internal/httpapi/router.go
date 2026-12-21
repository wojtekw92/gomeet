package httpapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"gomeet/internal/email"
	"gomeet/internal/google"
	"gomeet/internal/payment"
	"gomeet/internal/webui"

	"github.com/go-chi/chi/v5"
)

const maxRequestBodyBytes = 64 << 10

type routerRepository interface {
	publicRoutesRepository
	adminRoutesRepository
	workspaceRoutesRepository
}

type publicRoutesRepository interface {
	eventRepository
	guestDeclineRepository
	webui.PublicRepository
}

type adminRoutesRepository interface {
	authRepository
	adminBookingRepository
	eventRepository
	calendarRepository
	paymentRepository
}

type workspaceRoutesRepository interface {
	authRepository
	webui.Repository
}

type RouterConfig struct {
	Identity                         *IdentityProvider
	MCP                              MCPConfig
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

func NewRouter(repo routerRepository, _ ...string) http.Handler {
	return NewRouterWithEmailConfig(repo, nil, RouterConfig{HTTPSetupEnabled: true})
}

func NewRouterWithEmail(repo routerRepository, notifier *email.Notifier, _ ...string) http.Handler {
	return NewRouterWithEmailConfig(repo, notifier, RouterConfig{HTTPSetupEnabled: true})
}

func NewRouterWithEmailConfig(repo routerRepository, notifier *email.Notifier, config RouterConfig) http.Handler {
	router := chi.NewRouter()
	router.Use(securityHeaders)
	router.Use(limitRequestBody)
	limiter := newFixedWindowRateLimiter(config.TrustedProxyCIDRs)
	manualProvider := payment.NewManualProvider()
	requireConfiguredSameOrigin := func(next http.Handler) http.Handler {
		return requireSameOriginWithPublicURL(next, config.PublicURL)
	}

	mountRootRoute(router, repo)
	mountHealthRoutes(router, repo)
	if config.MCP.Enabled && config.MCP.Validate(config.Identity != nil) == nil {
		if config.MCP.OAuth {
			router.Handle(metadataPath, config.Identity.metadata(config.MCP))
		}
		router.Handle("/mcp", withRateLimit(limiter, "mcp", 120, time.Minute, newMCPHandler(repo, notifier, config)))
	}
	mountPublicRoutes(router, limiter, repo, manualProvider, notifier, config)
	mountAuthRoutes(router, limiter, repo, requireConfiguredSameOrigin, config)
	mountAdminRoutes(router, limiter, repo, notifier, requireConfiguredSameOrigin, config)
	mountWorkspaceRoutes(router, limiter, repo, notifier, requireConfiguredSameOrigin, config)

	return router
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func mountRootRoute(router chi.Router, repo authRepository) {
	router.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		count, err := repo.AdminCount()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if count == 0 {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}

		user, ok := loadCurrentUser(r, repo)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		workspacePath, err := defaultWorkspacePath(repo, user)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		http.Redirect(w, r, workspacePath, http.StatusSeeOther)
	})
}

func mountHealthRoutes(router chi.Router, repo any) {
	router.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	})
	router.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		_, _ = w.Write([]byte("ok\n"))
	})
	router.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		if !repositoryReady(repo) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("not ready\n"))
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
}

func repositoryReady(repo any) bool {
	checkRepo, ok := repo.(databaseCheckRepository)
	if !ok || checkRepo.CheckDatabase() != nil {
		return false
	}
	stateRepo, ok := repo.(migrationStateRepository)
	if !ok {
		return false
	}
	current, expected, err := stateRepo.MigrationState()
	return err == nil && expected > 0 && current == expected
}

func mountPublicRoutes(router chi.Router, limiter *fixedWindowRateLimiter, repo publicRoutesRepository, manualProvider checkoutProvider, notifier *email.Notifier, config RouterConfig) {
	publicBookingHandler := webui.NewPublicBookingHandlerWithConfig(repo, manualProvider, notifier, webui.PublicBookingConfig{PublicURL: config.PublicURL})
	cancelHandler := NewCancelBookingHandlerWithPublicURL(repo, notifier, config.PublicURL)
	guestDeclineHandler := NewGuestDeclineHandler(repo)

	router.Handle("/bookings/*", withRateLimit(limiter, "cancel", 20, time.Minute, bookingPathHandler(publicBookingHandler, cancelHandler, guestDeclineHandler)))
	router.Handle("/pages/*", withPublicRateLimit(limiter, "page-events", 120, time.Minute, pagePathHandler(publicBookingHandler, NewPageEventHandlerWithPublicURL(repo, manualProvider, notifier, config.PublicURL))))
	router.Handle("/events/*", withPublicRateLimit(limiter, "events", 120, time.Minute, NewEventHandlerWithPublicURL(repo, manualProvider, notifier, config.PublicURL)))
}

func limitRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !stateChangingMethod(r.Method) || r.Body == nil {
			next.ServeHTTP(w, r)
			return
		}
		if r.ContentLength > maxRequestBodyBytes {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body is too large")
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
		_ = r.Body.Close()
		if err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body is too large")
				return
			}
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "could not read request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		next.ServeHTTP(w, r)
	})
}

func stateChangingMethod(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func mountAuthRoutes(router chi.Router, limiter *fixedWindowRateLimiter, repo authRepository, requireConfiguredSameOrigin func(http.Handler) http.Handler, config RouterConfig) {
	if config.HTTPSetupEnabled {
		router.Handle("/setup", withRateLimit(limiter, "setup", 20, time.Minute, requireConfiguredSameOrigin(newSetupHandler(repo, config.SecureCookies))))
	}
	if p := config.Identity; p != nil {
		router.Method("GET", "/auth/oidc/login", withRateLimit(limiter, "login", 20, time.Minute, http.HandlerFunc(p.start)))
		router.Method("POST", "/auth/oidc/link", withRateLimit(limiter, "login", 20, time.Minute, requireConfiguredSameOrigin(http.HandlerFunc(p.start))))
		router.Method("GET", "/auth/oidc/callback", withRateLimit(limiter, "oidc-callback", 30, time.Minute, http.HandlerFunc(p.callback)))
	}
	router.Handle("/login", withRateLimit(limiter, "login", 20, time.Minute, requireConfiguredSameOrigin(newLoginHandler(repo, config))))
	router.Handle("/logout", requireConfiguredSameOrigin(newLogoutHandler(repo, config.SecureCookies)))
}

func mountAdminRoutes(router chi.Router, limiter *fixedWindowRateLimiter, repo adminRoutesRepository, notifier *email.Notifier, requireConfiguredSameOrigin func(http.Handler) http.Handler, config RouterConfig) {
	router.Handle("/admin/bookings", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(NewAdminBookingHandlerWithPublicURL(repo, notifier, config.PublicURL)))))
	router.Handle("/admin/bookings/*", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(NewAdminBookingHandlerWithPublicURL(repo, notifier, config.PublicURL)))))
	router.Handle("/admin/pages/*", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, authorizePageRoute(repo), requireConfiguredSameOrigin(NewAdminPageHandlerWithPublicURL(repo, notifier, config.PublicURL)))))
	router.Handle("/admin/events/*", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, authorizeDefaultPage(repo), requireConfiguredSameOrigin(NewAdminEventHandler(repo)))))
	adminUsersHandler := adminUsersRouteHandler(repo)
	router.Handle("/admin/status", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(NewAdminStatusHandler(repo, config)))))
	router.Handle("/admin/users", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(adminUsersHandler))))
	router.Handle("/admin/users/*", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(NewAdminCalendarHandler(repo)))))
	router.Handle("/admin/email/test", withRateLimit(limiter, "admin", 60, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(newAdminEmailTestHandler(notifier, config.SMTPConfigured)))))
	router.Handle("/payments/manual/*", withRateLimit(limiter, "payments", 20, time.Minute, requireAdminAPI(repo, nil, requireConfiguredSameOrigin(NewManualPaymentConfirmHandlerWithPublicURL(repo, notifier, config.PublicURL)))))

	router.Handle("/ui/assets/*", webui.NewAssetHandler())
}

func mountWorkspaceRoutes(router chi.Router, limiter *fixedWindowRateLimiter, repo workspaceRoutesRepository, notifier *email.Notifier, requireConfiguredSameOrigin func(http.Handler) http.Handler, config RouterConfig) {
	googleRepo, hasGoogleRepo := repo.(googleConnectionRepository)
	googleOAuth := config.GoogleOAuth
	if !hasGoogleRepo {
		googleOAuth = google.OAuthConfig{}
	}
	if hasGoogleRepo && googleOAuth.Configured() {
		googleHandler := requireSignedIn(repo, requireConfiguredSameOrigin(newGoogleCalendarHandler(googleRepo, googleOAuth, config.PublicURL, config.SecureCookies)))
		router.Handle("/app/google/*", withRateLimit(limiter, "google", 30, time.Minute, googleHandler))
	}
	workspaceHandler := protectWorkspace(repo, requireConfiguredSameOrigin(webui.NewHandlerWithGoogle(repo, notifier, config.PublicURL, googleOAuth.Configured())))
	router.Handle("/app/pages/{pageSlug}/workspace", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/preview", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/bookings/{uid}", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/bookings/{uid}/cancel", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/bookings/{uid}/confirm-payment", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/calendar", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/calendar/sync", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/calendar/caldav", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/calendar/invites", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/events/new", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/events", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/events/{eventSlug}/edit", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
	router.Handle("/app/pages/{pageSlug}/workspace/events/{eventSlug}", withRateLimit(limiter, "workspace", 120, time.Minute, workspaceHandler))
}

func adminUsersRouteHandler(repo any) http.Handler {
	if usersRepo, ok := repo.(adminUsersRepository); ok {
		return NewAdminUsersHandler(usersRepo)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
}

func pagePathHandler(publicHandler, jsonHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicPagePath(r.URL.Path) {
			publicHandler.ServeHTTP(w, r)
			return
		}

		jsonHandler.ServeHTTP(w, r)
	})
}

func bookingPathHandler(publicHandler, cancelHandler, guestDeclineHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(strings.Trim(r.URL.Path, "/"), "/success") {
			publicHandler.ServeHTTP(w, r)
			return
		}
		if _, _, ok := guestDeclinePath(r.URL.Path); ok {
			guestDeclineHandler.ServeHTTP(w, r)
			return
		}

		cancelHandler.ServeHTTP(w, r)
	})
}

func publicPagePath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "pages" && parts[1] != "" && parts[2] == "events" && parts[3] != "" {
		return true
	}
	if len(parts) != 5 || parts[0] != "pages" || parts[1] == "" || parts[2] != "events" || parts[3] == "" {
		return false
	}

	return parts[4] == "calendar-month" || parts[4] == "calendar-week" || parts[4] == "booking-slots" || parts[4] == "book"
}
