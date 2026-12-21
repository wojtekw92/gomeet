# GoMeet Implementation Context

This file captures the current product and engineering context that should remain stable across development sessions. Coding rules live in `AGENTS.md`; detailed operations live in `docs/PRODUCTION.md` and `docs/OPERATOR_GUIDE.md`; the current release and deployment handover lives in `docs/HANDOVER.md`.

## Product Boundary

GoMeet is a small self-hosted booking system for private beta use. Invitees book anonymously. Operators manage workspaces, events, users, calendar sources, bookings, and manual payments through authenticated server-rendered pages.

Payments are intentionally manual. GoMeet can hold a slot, collect payment instructions and references, expire unpaid holds, and let an authenticated operator confirm payment. It does not settle payments automatically.

Calendar integration reads busy time from private iCal URLs. Confirmed bookings can be put into each host's own calendar through Google OAuth (`calendar.events` scope), any CalDAV server with an app password, or calendar invites attached to host notification emails. It does not provide Microsoft OAuth, provider push notifications, or reading busy time through OAuth or CalDAV.

## Architecture

- Go 1.26.12 application with `chi`, `templ`, and `go-sqlite3`.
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
- Google Calendar busy time is imported through its **Secret address in iCal format**.
- Calendar write-back rules live in `internal/calendarwrite`: confirmed bookings exist as events, everything else is removed; event IDs derive from the booking; state and retry backoff are stored per booking and provider in `calendar_writes`; events carry no attendees; iCal import ignores GoMeet-written events.
- Google write-back is enabled by `GOMEET_GOOGLE_CLIENT_ID` and `GOMEET_GOOGLE_CLIENT_SECRET`; CalDAV write-back is always available. Each host connects their own account; workers run every minute. See `docs/GOOGLE_CALENDAR.md` and `docs/CALDAV_AND_INVITES.md`.
- Host email invites are an opt-in per user (`users.booking_invite_emails`). Confirmed, paid, and rescheduled notifications attach `METHOD:REQUEST`; cancellations attach `METHOD:CANCEL`.
- Calendar source URLs are bearer credentials. SQLite stores the source URL and imported event UID, summary, start, and end values, so database files and backups must be protected.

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

## Current Handover Baseline

- Production-hardening baseline: `41a787e89234504ad5be3559e165de620337d46f`.
- Expected SQLite schema version: `26` (26 adds Google and CalDAV connections, calendar writes, and the host invite preference).
- Selected production topology: Docker Compose with Caddy and one GoMeet process per SQLite database.
- A clean full `v1.0.0-rc.1` evidence run passed for the baseline commit; details and the exact artifact identities are recorded in `docs/HANDOVER.md`.
- No RC tag exists and no Git remote is configured.
- Domain/DNS, SMTP, a published image digest, off-site backup storage, and target-environment rehearsals remain external deployment prerequisites.
- Documentation changes after the baseline commit require a new clean exact-SHA evidence run before tagging the newer commit.

## Remaining Operational Proof

Before a real beta deployment is considered ready, verify the target HTTPS proxy and canonical domain, deliver a real SMTP test and booking email, complete a real external iCal automatic-sync rehearsal, perform backup/restore on the target storage path and off-site destination, publish an immutable image digest, and configure authoritative edge bot/rate-limit protection.
