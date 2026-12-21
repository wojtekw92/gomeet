package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"gomeet/internal/auth"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type OIDCConfig struct {
	Enabled                        bool
	Issuer, ClientID, ClientSecret string
}

func (c OIDCConfig) Validate(publicURL string) error {
	if !c.Enabled {
		return nil
	}
	issuer, err := url.Parse(c.Issuer)
	if err != nil || issuer.Hostname() == "" || issuer.User != nil || issuer.RawQuery != "" || issuer.Fragment != "" || !identityURLAllowed(issuer) {
		return errors.New("GOMEET_OIDC_ISSUER must be an HTTPS issuer URL (HTTP allowed on loopback only)")
	}
	origin, err := url.Parse(publicURL)
	if err != nil || origin.Hostname() == "" || !identityURLAllowed(origin) {
		return errors.New("OIDC requires GOMEET_PUBLIC_URL with HTTPS or loopback HTTP")
	}
	if c.ClientID == "" || c.ClientSecret == "" {
		return errors.New("OIDC requires GOMEET_OIDC_CLIENT_ID and GOMEET_OIDC_CLIENT_SECRET")
	}
	return nil
}

func identityURLAllowed(u *url.URL) bool {
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
}

type identityRepository interface {
	authRepository
	SaveOIDCFlow(auth.OIDCFlow) error
	TakeOIDCFlow(string, string, time.Time) (auth.OIDCFlow, error)
	LinkOIDC(string, string, int64) error
	LoadOIDCUser(string, string) (auth.CurrentUser, error)
}

type IdentityProvider struct {
	repo       identityRepository
	config     OIDCConfig
	publicURL  string
	secure     bool
	client     *http.Client
	mu         sync.Mutex
	discovered *providerEndpoints
}

type providerEndpoints struct {
	oauth  oauth2.Config
	login  *oidc.IDTokenVerifier
	access *oidc.IDTokenVerifier
}

func NewIdentityProvider(repo identityRepository, c OIDCConfig, publicURL string, secure bool) (*IdentityProvider, error) {
	if !c.Enabled {
		return nil, nil
	}
	if err := c.Validate(publicURL); err != nil {
		return nil, err
	}
	if c.ClientID == strings.TrimSuffix(publicURL, "/")+"/mcp" {
		return nil, errors.New("OIDC client ID must differ from the MCP resource audience")
	}
	return &IdentityProvider{repo: repo, config: c, publicURL: strings.TrimSuffix(publicURL, "/"), secure: secure, client: &http.Client{Timeout: 10 * time.Second}}, nil
}

// Discover on first use so an identity provider outage cannot block local login.
func (p *IdentityProvider) endpoints(ctx context.Context) (*providerEndpoints, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discovered != nil {
		return p.discovered, nil
	}
	ctx = oidc.ClientContext(ctx, p.client)
	provider, err := oidc.NewProvider(ctx, p.config.Issuer)
	if err != nil {
		return nil, err
	}
	endpoint := provider.Endpoint()
	var info struct {
		Keys string `json:"jwks_uri"`
	}
	if err := provider.Claims(&info); err != nil {
		return nil, err
	}
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL, info.Keys} {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || !identityURLAllowed(u) || strings.HasPrefix(p.config.Issuer, "https:") && u.Scheme != "https" {
			return nil, errors.New("invalid provider endpoint")
		}
	}
	p.discovered = &providerEndpoints{
		oauth:  oauth2.Config{ClientID: p.config.ClientID, ClientSecret: p.config.ClientSecret, Endpoint: endpoint, RedirectURL: p.publicURL + "/auth/oidc/callback", Scopes: []string{oidc.ScopeOpenID}},
		login:  provider.VerifierContext(ctx, &oidc.Config{ClientID: p.config.ClientID}),
		access: provider.VerifierContext(ctx, &oidc.Config{ClientID: p.publicURL + "/mcp"}),
	}
	return p.discovered, nil
}

func (p *IdentityProvider) flowCookie(value string, age int) *http.Cookie {
	name := "gomeet_oidc"
	if p.secure {
		name = "__Host-gomeet_oidc"
	}
	return &http.Cookie{Name: name, Value: value, MaxAge: age, Path: "/", Secure: p.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

func (p *IdentityProvider) stateHash(state string) string {
	return auth.HashSessionToken(p.config.Issuer + "\x00" + p.config.ClientID + "\x00" + state)
}

func (p *IdentityProvider) start(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	var linkID int64
	if r.Method == http.MethodPost {
		user, err := p.repo.LoadLoginUserByEmail(r.PostFormValue("email"))
		if err != nil || !auth.CheckPassword(user.PasswordHash, r.PostFormValue("password")) {
			http.Error(w, "Invalid email or password.", 401)
			return
		}
		linkID = user.ID
	}
	endpoints, err := p.endpoints(r.Context())
	if err != nil {
		http.Error(w, "Single sign-on unavailable. Try password login.", 503)
		return
	}
	state, browser := rand.Text(), rand.Text()
	flow := auth.OIDCFlow{StateHash: p.stateHash(state), BrowserHash: auth.HashSessionToken(browser), Verifier: oauth2.GenerateVerifier(), Nonce: rand.Text(), LinkUserID: linkID, Next: safeNext(r.URL.Query().Get("next")), ExpiresAt: time.Now().Add(5 * time.Minute)}
	if err := p.repo.SaveOIDCFlow(flow); err != nil {
		http.Error(w, "Could not start sign-in.", 500)
		return
	}
	http.SetCookie(w, p.flowCookie(browser, 300))
	target := endpoints.oauth.AuthCodeURL(state, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier))
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (p *IdentityProvider) callback(w http.ResponseWriter, r *http.Request) {
	setNoStore(w)
	q := r.URL.Query()
	expired := p.flowCookie("", -1)
	cookie, err := r.Cookie(expired.Name)
	if err != nil || q.Get("state") == "" {
		http.Error(w, "Missing sign-in state.", 400)
		return
	}
	f, err := p.repo.TakeOIDCFlow(p.stateHash(q.Get("state")), auth.HashSessionToken(cookie.Value), time.Now())
	if err != nil {
		http.Error(w, "Invalid or expired sign-in. Start again.", 400)
		return
	}
	http.SetCookie(w, expired)
	if q.Get("code") == "" || q.Get("error") != "" || q.Has("iss") && q.Get("iss") != p.config.Issuer {
		http.Error(w, "Sign-in declined.", 401)
		return
	}
	id, err := p.exchange(r.Context(), q.Get("code"), f)
	if err != nil {
		http.Error(w, "Could not verify sign-in.", 401)
		return
	}
	if f.LinkUserID != 0 {
		if err := p.repo.LinkOIDC(id.Issuer, id.Subject, f.LinkUserID); err != nil {
			http.Error(w, "Could not link this identity.", 403)
			return
		}
	}
	user, err := p.repo.LoadOIDCUser(id.Issuer, id.Subject)
	if err != nil || f.LinkUserID != 0 && user.ID != f.LinkUserID {
		http.Error(w, "No matching active account. Link single sign-on from the login page first.", 403)
		return
	}
	next := f.Next
	if next == "" {
		next, err = defaultWorkspacePath(p.repo, user)
	}
	if err != nil || !createBrowserSession(w, p.repo, user.ID, p.secure) {
		http.Error(w, "Could not start session.", 500)
		return
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (p *IdentityProvider) exchange(ctx context.Context, code string, f auth.OIDCFlow) (*oidc.IDToken, error) {
	endpoints, err := p.endpoints(ctx)
	if err != nil {
		return nil, err
	}
	token, err := endpoints.oauth.Exchange(oidc.ClientContext(ctx, p.client), code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		return nil, err
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := endpoints.login.Verify(ctx, raw)
	if err != nil || id.Issuer != p.config.Issuer || id.Subject == "" || id.Nonce != f.Nonce || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) {
		return nil, errors.New("invalid ID token")
	}
	var claims struct {
		Party string `json:"azp"`
	}
	if err := id.Claims(&claims); err != nil || (len(id.Audience) > 1 || claims.Party != "") && claims.Party != p.config.ClientID {
		return nil, errors.New("invalid authorized party")
	}
	return id, nil
}
