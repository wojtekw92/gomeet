package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gomeet/internal/auth"
	"gomeet/internal/httpapi"
	"gomeet/internal/sqlite"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

const testOrigin = "https://meet.example.com"

type testIssuer struct {
	url                       string
	signer                    jose.Signer
	nonce, challenge, subject string
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &testIssuer{signer: signer, subject: "subject-1"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": p.url, "authorization_endpoint": p.url + "/authorize", "token_endpoint": p.url + "/token", "jwks_uri": p.url + "/keys", "id_token_signing_alg_values_supported": []string{"ES256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey}}})
		case "/token":
			if r.FormValue("code") != "good" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != p.challenge {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": "unused", "id_token": p.token(t, "web", "", p.nonce)})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *testIssuer) token(t *testing.T, aud, scope, nonce string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"iss": p.url, "sub": p.subject, "aud": aud, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "nonce": nonce, "scope": scope, "email": "host@example.com", "email_verified": true})
	if err != nil {
		t.Fatal(err)
	}
	signed, err := p.signer.Sign(data)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := signed.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (p *testIssuer) config() Config {
	return Config{PublicURL: testOrigin, SecureCookies: true, OIDC: httpapi.OIDCConfig{Enabled: true, Issuer: p.url, ClientID: "web", ClientSecret: "secret"}}
}

func TestOAuthMCPPermissions(t *testing.T) {
	db := openFileSQLite(t)
	defer db.Close()
	p := newTestIssuer(t)
	cfg := p.config()
	cfg.MCP = httpapi.MCPConfig{Enabled: true, OAuth: true, Admin: true, Write: true, Page: "default"}
	h, err := NewHandlerWithConfig(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewBookingRepository(db)
	admin, err := repo.BootstrapAdmin("host@example.com", "Host", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.LinkOIDC(p.url, p.subject, admin.ID); err != nil {
		t.Fatal(err)
	}
	member, err := repo.CreateLoginUser("member@example.com", "Member", "hash", false)
	if err != nil {
		t.Fatal(err)
	}
	u, err := repo.LoadLoginUserByEmail(member.Email)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.LinkOIDC(p.url, "subject-2", u.ID); err != nil {
		t.Fatal(err)
	}
	event := validPublicEventConfig()
	event.HostUserUID = admin.UID
	if err := repo.SaveEventConfig(event); err != nil {
		t.Fatal(err)
	}
	metadata := httptest.NewRecorder()
	h.ServeHTTP(metadata, httptest.NewRequest("GET", testOrigin+"/.well-known/oauth-protected-resource/mcp", nil))
	if !strings.Contains(metadata.Body.String(), p.url) || !strings.Contains(metadata.Body.String(), testOrigin+"/mcp") {
		t.Fatal(metadata.Body.String())
	}
	request := func(token, name, args string, status int) string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
		if name != "" {
			body = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
		}
		req := httptest.NewRequest("POST", testOrigin+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d want %d %s", name, w.Code, status, w.Body.String())
		}
		if status == 401 && !strings.Contains(w.Header().Get("WWW-Authenticate"), "resource_metadata") {
			t.Fatal(w.Header())
		}
		return w.Body.String()
	}
	const resource = testOrigin + "/mcp"
	const all = "gomeet:read gomeet:write gomeet:admin"
	request("", "", "", 401)
	request(p.token(t, "web", all, ""), "", "", 401)
	other := newTestIssuer(t)
	wrongKey := *p
	wrongKey.signer = other.signer
	request(wrongKey.token(t, resource, all, ""), "", "", 401)
	unlinked := *p
	unlinked.subject = "unknown"
	request(unlinked.token(t, resource, all, ""), "", "", 403)
	request(p.token(t, resource, "gomeet:write", ""), "", "", 403)
	read := p.token(t, resource, "gomeet:read", "")
	if tools := request(read, "", "", 200); strings.Contains(tools, "admin_") || strings.Contains(tools, "create_booking") {
		t.Fatal(tools)
	}
	if body := request(read, "admin_list_users", "{}", 200); !strings.Contains(body, `"error"`) {
		t.Fatal(body)
	}
	if body := request(read, "create_booking", "{}", 200); !strings.Contains(body, "unknown tool") {
		t.Fatal(body)
	}
	adminRead := p.token(t, resource, "gomeet:read gomeet:admin", "")
	if tools := request(adminRead, "", "", 200); !strings.Contains(tools, "admin_list_users") || strings.Contains(tools, "admin_set_member") {
		t.Fatal(tools)
	}
	full := p.token(t, resource, all, "")
	p.subject = "subject-2"
	limited := p.token(t, resource, all, "")
	request(limited, "", "", 403)
	if body := request(full, "admin_list_users", "{}", 200); !strings.Contains(body, member.Email) || strings.Contains(body, "password_hash") {
		t.Fatal(body)
	}
	if body := request(full, "admin_system_status", "{}", 200); !strings.Contains(body, `"ready":true`) {
		t.Fatal(body)
	}
	if body := request(full, "admin_save_workspace", `{"page_slug":"sales","name":"Sales"}`, 200); !strings.Contains(body, `"ok":true`) {
		t.Fatal(body)
	}
	if body := request(full, "admin_list_workspaces", "{}", 200); !strings.Contains(body, "Sales") {
		t.Fatal(body)
	}
	args := `{"page_slug":"default","user_uid":"` + member.UID + `"`
	if body := request(full, "admin_set_member", args+`,"role":"member"}`, 200); !strings.Contains(body, `"ok":true`) {
		t.Fatal(body)
	}
	if tools := request(limited, "", "", 200); strings.Contains(tools, "admin_") || !strings.Contains(tools, "create_booking") {
		t.Fatal(tools)
	}
	if body := request(limited, "list_event_types", "{}", 200); strings.Contains(body, event.Slug) || !strings.Contains(body, `"events":[]`) {
		t.Fatal(body)
	}
	if body := request(limited, "admin_list_users", "{}", 200); !strings.Contains(body, `"error"`) {
		t.Fatal(body)
	}
	create := `{"host_email":"member@example.com","slug":"office-hours","name":"Office hours","timezone":"Europe/Warsaw","duration_minutes":30,"availability":[{"weekday":"Monday","start":"09:00","end":"11:00"}]}`
	if body := request(full, "admin_create_event_type", create, 200); !strings.Contains(body, "/pages/default/events/office-hours") {
		t.Fatal(body)
	}
	if body := request(full, "admin_create_event_type", create, 200); !strings.Contains(body, `"isError":true`) {
		t.Fatal("duplicate creation should fail", body)
	}
	if body := request(full, "admin_list_event_types", "{}", 200); !strings.Contains(body, "office-hours") || !strings.Contains(body, event.Slug) {
		t.Fatal(body)
	}
	if body := request(limited, "list_event_types", "{}", 200); !strings.Contains(body, "office-hours") || strings.Contains(body, event.Slug) {
		t.Fatal(body)
	}
	if body := request(full, "admin_list_bookings", `{"start":"2027-01-01T00:00:00Z","end":"2027-01-05T00:00:00Z"}`, 200); !strings.Contains(body, `"bookings":[]`) {
		t.Fatal(body)
	}
	if body := request(full, "admin_remove_member", args+`}`, 200); !strings.Contains(body, `"ok":true`) {
		t.Fatal(body)
	}
	request(limited, "", "", 403)
	if body := request(full, "admin_create_event_type", strings.ReplaceAll(create, "office-hours", "again"), 200); !strings.Contains(body, `"isError":true`) {
		t.Fatal("event creation must not grant membership", body)
	}
}

func TestOIDCLinkAndSignIn(t *testing.T) {
	db := openFileSQLite(t)
	defer db.Close()
	p := newTestIssuer(t)
	h, err := NewHandlerWithConfig(db, p.config())
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewBookingRepository(db)
	hash, err := auth.HashPassword("local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := repo.BootstrapAdmin("host@example.com", "Host", hash)
	if err != nil {
		t.Fatal(err)
	}
	request := func(path, form string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		method := "GET"
		if form != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, testOrigin+path, strings.NewReader(form))
		r.Header.Set("Origin", testOrigin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("/login", "", nil); !strings.Contains(w.Body.String(), "/auth/oidc/login") {
		t.Fatal("missing single sign-on link")
	}
	if w := request("/login", "email=host@example.com&password=incorrect", nil); w.Code != 401 || !strings.Contains(w.Body.String(), "/auth/oidc/login") {
		t.Fatal("SSO missing after failed password login")
	}
	if w := request("/auth/oidc/link", "email=host@example.com&password=incorrect", nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	start := func(path, form string) (string, []*http.Cookie) {
		t.Helper()
		w := request(path, form, nil)
		u, err := url.Parse(w.Header().Get("Location"))
		if err != nil || u.String() == "" {
			t.Fatal(w.Code, w.Body.String())
		}
		q := u.Query()
		p.nonce = q.Get("nonce")
		p.challenge = q.Get("code_challenge")
		if q.Get("redirect_uri") != testOrigin+"/auth/oidc/callback" || p.nonce == "" || q.Get("state") == "" || p.challenge == "" || q.Get("code_challenge_method") != "S256" {
			t.Fatal(q)
		}
		return "/auth/oidc/callback?code=good&state=" + url.QueryEscape(q.Get("state")), w.Result().Cookies()
	}
	path, cookies := start("/auth/oidc/login", "")
	if w := request(path, "", cookies); w.Code != 403 {
		t.Fatalf("email alone granted access: %d", w.Code)
	}
	path, cookies = start("/auth/oidc/link", "email=host@example.com&password=local-password")
	if w := request(path, "", nil); w.Code != 400 {
		t.Fatalf("missing cookie: %d", w.Code)
	}
	if w := request(path+"wrong", "", cookies); w.Code != 400 {
		t.Fatalf("bad state: %d", w.Code)
	}
	if w := request(path, "", cookies); w.Code != 303 {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	if w := request(path, "", cookies); w.Code != 400 {
		t.Fatalf("replay: %d", w.Code)
	}
	path, cookies = start("/auth/oidc/login", "")
	p.nonce = "wrong"
	if w := request(path, "", cookies); w.Code != 401 {
		t.Fatalf("bad nonce: %d", w.Code)
	}
	path, cookies = start("/auth/oidc/login?next=/admin/status", "")
	w := request(path, "", cookies)
	if w.Code != 303 || w.Header().Get("Location") != "/admin/status" {
		t.Fatal(w.Code, w.Header())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "gomeet_session" {
			signedIn, err := repo.LoadSession(auth.HashSessionToken(cookie.Value), time.Now())
			if err != nil || signedIn.ID != user.ID || !cookie.Secure || !cookie.HttpOnly {
				t.Fatal("invalid local session")
			}
			return
		}
	}
	t.Fatal("missing session")
}
