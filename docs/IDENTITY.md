# OpenID Connect and delegated OAuth 2.0

GoMeet supports one OpenID Connect issuer. The provider signs users in and issues tokens. GoMeet is the web client for sign-in and the **resource server** for MCP. Register your agent as a separate OAuth client. Google Calendar credentials are independent.

## 1. Register the GoMeet web client

Create a confidential web application at your provider. Enable Authorization Code with PKCE (S256), the `openid` scope and a query-mode callback. Register this exact redirect URI, replacing the hostname:

```text
https://meet.example.com/auth/oidc/callback
```

Set these variables in the private `.env` or Kubernetes Secret. The issuer is the exact `issuer` from discovery, including the realm or tenant path. Do not append `/.well-known/openid-configuration`.

```dotenv
GOMEET_PUBLIC_URL=https://meet.example.com
GOMEET_SECURE_COOKIES=true
GOMEET_OIDC_ENABLED=true
GOMEET_OIDC_ISSUER=https://id.example.com/realms/team
GOMEET_OIDC_CLIENT_ID=gomeet-web
GOMEET_OIDC_CLIENT_SECRET=
```

Fill in the web client secret. Back up SQLite before upgrading: migration 27 adds identity links and short-lived sign-in state. Rebuild and restart with the same Compose files you normally use (`docker compose up -d --build gomeet`). The provider must be reachable from the GoMeet server for discovery, token exchange and signing keys. Discovery is lazy so password login still works during an outage.

## 2. Link each account once

1. Bootstrap the first local administrator as usual. In **Users & access**, create login accounts and grant workspace access to other hosts.
2. On `/login`, enter the GoMeet email and password and choose **Link single sign-on**. Complete the provider login in the same browser within five minutes. Choose the identity you intend to use for this account.
3. Sign out of GoMeet, then use **Sign in with SSO**. The account keeps its existing calendar, workspaces and permissions.

An identity is identified by the exact `(iss, sub)` pair. Linking requires a local password, and neither an email match nor a provider role creates an account or grants admin access. A second identity cannot overwrite an existing link. GoMeet does not automatically provision users. Sign-out ends the local session only; password login is still available. Disabling an identity at the provider alone does not end existing GoMeet sessions or revoke already-issued JWTs. Manage access in GoMeet as well.

## 3. Authorize the agent

Skip this section for browser SSO alone. For delegated MCP, register your agent with its own callback URI and use Authorization Code with PKCE. The agent handles user consent, token acquisition and refresh. Never share the GoMeet web client secret with the agent.

Configure the provider to issue short-lived **signed JWT access tokens** for the resource `https://meet.example.com/mcp`. Use this exact URL as the audience, without a trailing slash. Reserve it for access tokens. Send it as `resource` in authorization and token requests where supported; some providers need an audience mapper. Use an asymmetric signing algorithm supported by the provider's OIDC discovery metadata and publish the signing key in its JWKS.

| Claim | Required value |
| --- | --- |
| `iss` | Configured OIDC issuer |
| `sub` | Same stable subject as the linked browser identity |
| `aud` | Includes `<GOMEET_PUBLIC_URL>/mcp`, excludes the browser client ID |
| `exp` | Future expiration time |
| `scope` | Space-separated string including `gomeet:read`; add `gomeet:write` and/or `gomeet:admin` as needed |

If the provider uses pairwise subjects, configure a shared subject sector so both clients see the same subject. Opaque access tokens and ID tokens are not supported as MCP credentials. Do not pass your agent's own API token to GoMeet.

```dotenv
GOMEET_MCP_ENABLED=true
GOMEET_MCP_OAUTH=true
GOMEET_MCP_PAGE=default
GOMEET_MCP_WRITE=false
GOMEET_MCP_ADMIN=false
GOMEET_MCP_TOKEN=
GOMEET_MCP_HOST_EMAIL=
```

Restart GoMeet. The agent can discover the authorization server and scopes at `/.well-known/oauth-protected-resource/mcp`. Send the user's access token as `Authorization: Bearer <access-token>` on every request to `/mcp`. Follow the [MCP examples](MCP.md#try-a-read-only-call) to check `tools/list` and try `list_event_types`.

Start with `gomeet:read`. Enable [admin tools](MCP.md#administration-tools) and writes independently. Re-run `tools/list` after changing users or scopes. Never share a cached user token or tool list between users. Static credentials are rejected in OAuth mode.
