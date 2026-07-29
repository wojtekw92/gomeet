# GoMeet Implementation Context

This file captures the current product and engineering context that should remain stable across development sessions. Coding rules live in `AGENTS.md`; detailed operations live in `docs/PRODUCTION.md` and `docs/OPERATOR_GUIDE.md`.

## Product Boundary

GoMeet is a small self-hosted booking system for private beta use. Invitees book anonymously. Operators manage workspaces, events, users, calendar sources, bookings, and manual payments through authenticated server-rendered pages.

Payments are intentionally manual. GoMeet can hold a slot, collect payment instructions and references, expire unpaid holds, and let an authenticated operator confirm payment. It does not settle payments automatically.

Calendar integration uses periodic reads from private iCal URLs. It does not provide Google or Microsoft OAuth, provider push notifications, or two-way calendar writes.

## Architecture

- Go 1.25.12 application with `chi`, `templ`, and `go-sqlite3`.
- Server-rendered HTML with local htmx, Alpine, CSS, and JavaScript assets.
- One GoMeet process per SQLite database.
- SQLite is the durable store for users, sessions, workspaces, events, bookings, calendar sources, busy windows, payment history, and queued email.
- SMTP is the external email dependency.
- A public HTTPS reverse proxy is required for production use.

## Workspaces And Access

- Workspaces are stored as pages and addressed by slug under `/app/pages/{slug}/workspace` and `/pages/{slug}/events/{event}`.
- Global administrators can access every workspace and manage users, global access, system status, and workspace membership.
- Non-global users can access explicitly assigned workspaces.
- Workspace roles `member`, `admin`, and `owner` are labels with equal permissions during beta.
- The main workspace masthead contains workspace switching, Create event, an Admin menu, readiness state, and section navigation.
- The People directory includes login-enabled users and workspace identities without credentials. Existing identities can have login enabled with a temporary password.

## Calendar Synchronization

- Enabled sources sync once during application startup and then every `GOMEET_CALENDAR_SYNC_INTERVAL`, default `15m`.
- `GOMEET_CALENDAR_SYNC_INTERVAL=0s` disables the worker.
- Each source is fetched independently; one failure does not block other sources.
- Fetching accepts public HTTPS targets and rejects localhost, private, link-local, unsafe DNS results, and unsafe redirects.
- Responses and recurrence expansion are bounded.
- Successful imports replace that source's busy windows. Failed imports retain the previous successful busy windows and record failure state.
- Public availability combines confirmed bookings, active paid holds, and enabled imported busy windows for the event host.
- Sync now remains available for setup verification and troubleshooting.

## Email And Background Work

- Booking notifications are queued in SQLite and delivered with at-least-once semantics.
- SMTP must be configured before relying on customer or host notifications.
- Background workers handle queued email, pending paid-hold expiry, and automated calendar synchronization.
- `/admin/status` reports database/migration state, worker freshness, email queues, paid holds, and calendar warnings/failures.

## Deployment And Domains

- Docker Compose is the supported container path; systemd is also documented.
- The app should listen on localhost or a private container network behind Caddy, Nginx, Traefik, or another HTTPS reverse proxy.
- `GOMEET_PUBLIC_URL` is the single canonical public origin for one instance.
- Redirect additional hostnames to the canonical origin. Per-workspace custom domains and multiple active canonical origins on one instance are not supported.
- `GOMEET_TRUSTED_PROXY_CIDRS` identifies immediate proxy peers whose `X-Forwarded-For` chains may be used for in-process per-client rate limiting; edge limits remain authoritative.
- Persist and back up the SQLite database safely with WAL awareness or SQLite online backup.

## Verification

Every completed change should pass:

```bash
/home/wojtek/go/bin/templ generate
gofmt -w <touched Go files>
go test ./...
node scripts/browser-smoke.mjs
git diff --check
```

Docker/package changes should also run:

```bash
scripts/docker-smoke.sh
```

## Remaining Operational Proof

Before a real beta deployment is considered ready, verify the target HTTPS proxy and canonical domain, deliver a real SMTP test and booking email, complete a real external iCal automatic-sync rehearsal, and perform backup/restore on the target storage path.
