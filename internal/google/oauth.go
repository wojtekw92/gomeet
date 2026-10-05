// Package google writes GoMeet bookings into a host's Google Calendar.
//
// It talks to Google's OAuth 2.0 and Calendar v3 REST endpoints directly with
// net/http. Only the calendar.events scope is requested, so GoMeet can create,
// update, and delete events but cannot read calendar settings or share data.
package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultAuthURL   = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultTokenURL  = "https://oauth2.googleapis.com/token"
	defaultRevokeURL = "https://oauth2.googleapis.com/revoke"
	scopes           = "openid email https://www.googleapis.com/auth/calendar.events"
	maxResponseBytes = 1 << 20
)

// ErrRevoked means Google no longer accepts the stored refresh token. The host
// has to connect Google Calendar again.
var ErrRevoked = errors.New("google calendar access was revoked")

type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	RevokeURL    string
	HTTP         *http.Client
}

type Token struct {
	AccessToken  string
	RefreshToken string
	Expiry       time.Time
	Email        string
}

func (c OAuthConfig) Configured() bool {
	return strings.TrimSpace(c.ClientID) != "" && strings.TrimSpace(c.ClientSecret) != ""
}

func (c OAuthConfig) AuthCodeURL(redirectURL, state string) string {
	query := url.Values{}
	query.Set("client_id", c.ClientID)
	query.Set("redirect_uri", redirectURL)
	query.Set("response_type", "code")
	query.Set("scope", scopes)
	query.Set("access_type", "offline")
	query.Set("prompt", "consent")
	query.Set("include_granted_scopes", "true")
	query.Set("state", state)
	return defaultIfEmpty(c.AuthURL, defaultAuthURL) + "?" + query.Encode()
}

func (c OAuthConfig) Exchange(ctx context.Context, redirectURL, code string, now time.Time) (Token, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURL)
	token, err := c.requestToken(ctx, form, now)
	if err != nil {
		return Token{}, fmt.Errorf("exchange google authorization code: %w", err)
	}
	if token.RefreshToken == "" {
		return Token{}, fmt.Errorf("exchange google authorization code: google did not return a refresh token")
	}
	return token, nil
}

func (c OAuthConfig) Refresh(ctx context.Context, refreshToken string, now time.Time) (Token, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	token, err := c.requestToken(ctx, form, now)
	if err != nil {
		return Token{}, fmt.Errorf("refresh google access token: %w", err)
	}
	return token, nil
}

// Revoke asks Google to forget the grant. Callers treat failures as best effort.
func (c OAuthConfig) Revoke(ctx context.Context, refreshToken string) error {
	form := url.Values{}
	form.Set("token", refreshToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, defaultIfEmpty(c.RevokeURL, defaultRevokeURL), strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("revoke google token: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("revoke google token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke google token: status %d", resp.StatusCode)
	}
	return nil
}

func (c OAuthConfig) requestToken(ctx context.Context, form url.Values, now time.Time) (Token, error) {
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, defaultIfEmpty(c.TokenURL, defaultTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.client().Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresIn        int    `json:"expires_in"`
		IDToken          string `json:"id_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&body); err != nil {
		return Token{}, fmt.Errorf("decode token response (status %d): %w", resp.StatusCode, err)
	}
	if body.Error == "invalid_grant" {
		return Token{}, ErrRevoked
	}
	if resp.StatusCode != http.StatusOK || body.Error != "" {
		return Token{}, fmt.Errorf("token endpoint status %d: %s %s", resp.StatusCode, body.Error, body.ErrorDescription)
	}
	if body.AccessToken == "" {
		return Token{}, fmt.Errorf("token response has no access token")
	}

	return Token{
		AccessToken:  body.AccessToken,
		RefreshToken: body.RefreshToken,
		Expiry:       now.Add(time.Duration(body.ExpiresIn) * time.Second),
		Email:        emailFromIDToken(body.IDToken),
	}, nil
}

func (c OAuthConfig) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// emailFromIDToken reads the email claim for display only. The token comes
// straight from Google's token endpoint over TLS, so it is not used for any
// authorization decision and its signature is not checked.
func emailFromIDToken(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return claims.Email
}

func defaultIfEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
