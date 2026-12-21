# Connect a backend to GoMeet

Use a **Streamable HTTP** MCP client with custom request headers. GoMeet serves stateless JSON responses at `https://meet.example.com/mcp` in the same process as the booking site. No separate MCP service or browser session is required.

## Choose an access mode

For a multi-user agent, follow [OpenID Connect and delegated OAuth](IDENTITY.md). Each access token represents one linked GoMeet account. The six scheduling tools are scoped to that host in `GOMEET_MCP_PAGE`. The server checks current access on every request. `gomeet:read` is required; writes also require `gomeet:write` and `GOMEET_MCP_WRITE=true`.

For a trusted backend acting for just one host, use the static configuration below. The two modes are mutually exclusive. Static tokens cannot access admin tools.

## Single-host static token

Create a GoMeet login and an event owned by that account. Generate a random secret with `openssl rand -hex 32`. Store it in the server's private `.env` and in the calling backend's secret store.

```dotenv
GOMEET_MCP_ENABLED=true
GOMEET_MCP_OAUTH=false
GOMEET_MCP_ADMIN=false
GOMEET_MCP_TOKEN=
GOMEET_MCP_HOST_EMAIL=host@example.com
GOMEET_MCP_PAGE=default
GOMEET_MCP_WRITE=false
```

Fill in the token before starting. GoMeet rejects enabled configurations with a missing host or a token shorter than 32 characters. Use the workspace slug from `/app/pages/<slug>/workspace`. Rebuild and restart GoMeet using your usual Compose files (`docker compose up -d --build gomeet`). For k3s, update the Secret and restart the deployment.

The token acts for **one host on one workspace**, even for an administrator. GoMeet checks the login and workspace access on each request. The client cannot choose a different host or workspace. Rotate the token by replacing it on both sides and restarting GoMeet.

## Try a read-only call

Set `MCP_BEARER` in the **client** environment to the user's OAuth access token or the configured static token. This example uses Bash and `curl` to show the wire format. A normal MCP SDK handles initialization and version negotiation automatically.

```bash
endpoint=https://meet.example.com/mcp
mcp() {
  curl --fail-with-body -sS "$endpoint" \
    -H "Authorization: Bearer ${MCP_BEARER:?set the client token}" \
    -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2025-06-18' \
    --data "$1"
}

mcp '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"scheduler","version":"1.0"}}}'
mcp '{"jsonrpc":"2.0","method":"notifications/initialized"}'
mcp '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'
mcp '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_event_types","arguments":{}}}'
```

Read `result.structuredContent.events`. Use an `event_slug` from that list and a future date in the event's time zone:

```json
{
  "jsonrpc": "2.0",
  "id": 4,
  "method": "tools/call",
  "params": {
    "name": "get_availability",
    "arguments": {"event_slug": "intro-call", "date": "2027-01-11"}
  }
}
```

## Tool contract

| Tool | Arguments | Structured result |
| --- | --- | --- |
| `list_event_types` | `{}` | `events` with slug, name, time zone, duration, paid flag and public URL |
| `get_availability` | `event_slug`, `date` (`YYYY-MM-DD`) | `slots` with RFC3339 `start` and `end` |
| `list_bookings` | `start`, `end` (RFC3339, up to 31 days apart) | `bookings` overlapping the interval, including cancellations |
| `create_booking` | `event_slug`, `start_at`, `customer_name`, `customer_email`; optional `customer_phone`, `customer_notes` | Booking summary |
| `reschedule_booking` | `uid`, `start_at` | Updated booking summary |
| `cancel_booking` | `uid` | Cancelled booking summary |

The last three tools are only registered with `GOMEET_MCP_WRITE=true`. Use a slot's exact `start` for `start_at`. Store the returned `uid` in your product. Booking summaries include `uid`, `event_slug`, `status`, `customer_name`, `customer_email`, `start`, and `end`. Private management links and guest tokens are never returned.

Writes use normal scheduling and notification rules. Paid events create a pending hold, not a completed payment. Check both JSON-RPC `error` and `result.isError`. Availability can change between calls. After a timeout, check `list_bookings` before retrying a write; there is no idempotency key.

## Administration tools

Set `GOMEET_MCP_ADMIN=true` in OAuth mode. Admin calls require a **global GoMeet administrator** with both `gomeet:read` and `gomeet:admin`. They are unavailable by name and absent from discovery for all other users. Admin writes additionally require `gomeet:write` and `GOMEET_MCP_WRITE=true`. Workspace role labels do not grant global privileges.

| Tool | Arguments | Scope of action |
| --- | --- | --- |
| `admin_system_status` | `{}` | Instance readiness, delivery counts, sync failures, pending holds |
| `admin_list_users` | `{}` | Instance directory, login and global admin status |
| `admin_list_workspaces` | `{}` | All workspaces and memberships |
| `admin_list_event_types` | `{}` | All hosts on the configured workspace |
| `admin_list_bookings` | `start`, `end` | All hosts on the configured workspace; same window as `list_bookings` |
| `admin_save_workspace` | `page_slug`, `name` | Create or rename a workspace across the instance |
| `admin_set_member` | `page_slug`, `user_uid`, `role` | Grant or update access on any workspace; `member`, `admin`, `owner` |
| `admin_remove_member` | `page_slug`, `user_uid` | Remove membership on any workspace |
| `admin_create_event_type` | See below | Publish a free event for an eligible host on the configured workspace |

Example arguments for `admin_create_event_type`:

```json
{
  "host_email": "host@example.com",
  "slug": "office-hours",
  "name": "Office hours",
  "timezone": "Europe/Warsaw",
  "duration_minutes": 30,
  "availability": [{"weekday": "Monday", "start": "09:00", "end": "11:00"}]
}
```

The host must already have workspace access. The slot interval is the meeting duration, with a 30-day booking horizon. Existing slugs are never overwritten. The result includes the public URL.

## Handling responses

This is a trusted backend integration. Keep the token out of browser code. It can read customer details for every booking in scope, including bookings made outside your product. Your backend must authorize its own users and check which booking IDs they may access. Do not pass the token directly to end users.

`404` means the endpoint is disabled or the path is wrong. `401` means a missing or invalid bearer token. `403` indicates a missing read scope, unlinked or unavailable account, missing workspace access, or a rejected Origin. Server-to-server clients should omit `Origin`. The endpoint accepts up to 64 KiB per request and is rate limited to 120 requests per minute per client IP.
