package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	metadataPath = "/.well-known/oauth-protected-resource/mcp"
	readScope    = "gomeet:read"
	writeScope   = "gomeet:write"
	adminScope   = "gomeet:admin"
)

func (p *IdentityProvider) metadata(c MCPConfig) http.Handler {
	scopes := []string{readScope}
	if c.Write {
		scopes = append(scopes, writeScope)
	}
	if c.Admin {
		scopes = append(scopes, adminScope)
	}
	return mcpauth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource: p.publicURL + "/mcp", AuthorizationServers: []string{p.config.Issuer}, ScopesSupported: scopes, BearerMethodsSupported: []string{"header"},
	})
}

func (p *IdentityProvider) verifyAccessToken(ctx context.Context, raw string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	endpoints, err := p.endpoints(ctx)
	if err != nil {
		return nil, mcpauth.ErrInvalidToken
	}
	// The verifier checks the provider's signature, issuer, expiration and dedicated resource audience.
	token, err := endpoints.access.Verify(ctx, raw)
	if err != nil || token.Issuer != p.config.Issuer || token.Subject == "" || slices.Contains(token.Audience, p.config.ClientID) {
		return nil, mcpauth.ErrInvalidToken
	}
	var claims struct {
		Scope     string `json:"scope"`
		NotBefore int64  `json:"nbf"`
		TokenUse  string `json:"token_use"`
	}
	if err := token.Claims(&claims); err != nil || claims.NotBefore > time.Now().Unix() || claims.TokenUse != "" && claims.TokenUse != "access" {
		return nil, mcpauth.ErrInvalidToken
	}
	return &mcpauth.TokenInfo{UserID: token.Subject, Scopes: strings.Fields(claims.Scope), Expiration: token.Expiry}, nil
}
