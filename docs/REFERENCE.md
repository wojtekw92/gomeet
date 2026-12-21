# GoMeet configuration and API reference

Run the examples from the repository root. For a first deployment, follow the [single-server quick start](PRODUCTION.md#single-server-quick-start).

GoMeet is a self-hosted booking app for small operators who want simple scheduling, private customer data, and human-controlled paid bookings without a SaaS account in the middle.

It is built for private beta use by consultants, service providers, tutors, clinics, and small teams that can operate their own instance and are comfortable confirming payments manually. GoMeet is not a fit yet if you need hosted onboarding, Stripe checkout, Microsoft 365 calendar sign-in, automatic team routing, marketplace workflows, or a no-admin self-serve product.

The core promise is a boring, understandable booking system: publish event links, collect booking details, block busy time from configured iCal sources, send email notifications through your SMTP provider, and keep the data in SQLite under your control.

See `docs/PRODUCT.md` for the private beta positioning, intended users, and current boundaries.

See `docs/HANDOVER.md` for the current release baseline, passed evidence, production prerequisites, and next deployment steps.

## Development

Run the server:

```bash
go run ./cmd/gomeet
```

By default the server listens on `:8080` and stores data in `gomeet.db`.

Optional app and Docker Compose environment variables:

```bash
GOMEET_ENV=development # development (default) or production
GOMEET_ADDR=:8080
GOMEET_DB_PATH=gomeet.db
GOMEET_HTTP_PORT=8080 # Docker Compose host port; app still listens on GOMEET_ADDR inside the container
GOMEET_VERSION=development # Docker build metadata shown on /admin/status
GOMEET_COMMIT=unknown
GOMEET_PUBLIC_URL=https://meet.example.com # absolute base URL used in email links
GOMEET_SECURE_COOKIES=true # set when serving through HTTPS
GOMEET_HTTP_SETUP_ENABLED=true # defaults true in development and false in production; production rejects true
GOMEET_TRUSTED_PROXY_CIDRS=127.0.0.1/32 # comma-separated immediate reverse proxy CIDRs; required in production
GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL=1m # 0s disables the worker in development; production requires a positive value
GOMEET_EMAIL_WORKER_DISABLED=false # production requires the queued email worker
GOMEET_EMAIL_WORKER_INTERVAL=30s
GOMEET_EMAIL_WORKER_BATCH_SIZE=10 # valid range: 1-100
GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT=15m
GOMEET_CALENDAR_SYNC_INTERVAL=15m # set 0s to disable automatic calendar sync
```

`GOMEET_PUBLIC_URL` is optional for local development. Set it in production so booking manage/cancel links and guest decline links in emails are absolute URLs.

Email delivery uses a no-op sender in development when SMTP is omitted. Production requires SMTP before startup. Host, port, and from are required; username and password are optional but must be supplied together:

```bash
GOMEET_SMTP_HOST=smtp.example.com
GOMEET_SMTP_PORT=587
GOMEET_SMTP_USERNAME=user
GOMEET_SMTP_PASSWORD=secret
GOMEET_SMTP_FROM='GoMeet <noreply@example.com>'
GOMEET_SMTP_REQUIRE_TLS=false # defaults false in development and true in production; production rejects false
```

Boolean environment variables accept only `true` or `false`. Browser setup defaults to enabled in development and disabled in production. Required SMTP STARTTLS defaults to disabled in development for local relays and enabled in production. Production rejects browser setup or plaintext SMTP delivery, and also requires an HTTPS `GOMEET_PUBLIC_URL`, secure cookies, at least one valid `GOMEET_TRUSTED_PROXY_CIDRS` entry, an enabled email worker with a positive interval, and a positive pending paid booking expiry interval.

The email worker sends queued messages through SMTP with a bounded 30 second timeout and honors context deadlines where practical, so a stalled SMTP server fails for retry instead of blocking indefinitely.

## Production Checklist

- For day-to-day beta operations, use `docs/OPERATOR_GUIDE.md` for the concise guide to first admin setup, event creation, sharing links, free and manual paid bookings, calendar sync, email/status checks, backups, and limitations.
- See `docs/PRODUCTION.md` for practical operator notes, including systemd deployment, HTTPS reverse proxy setup, SQLite backup/restore, SMTP troubleshooting, and runbooks.
- To deploy on k3s/Kubernetes, see `docs/K3S.md` (manifests in `deploy/k3s/`, `kubectl apply -k deploy/k3s/`).
- See `CONTEXT.md` for the current implementation boundaries, architecture, operational assumptions, and verification commands.
- Set `GOMEET_ENV=production`; unknown values are rejected at startup.
- Before exposing the service through a reverse proxy or publishing its DNS, bootstrap the first admin with `gomeet bootstrap-admin`; production does not serve `/setup`.
- Set `GOMEET_PUBLIC_URL` to the public HTTPS origin, for example `https://meet.example.com`, so email links point at the real site.
- Run GoMeet behind an HTTPS reverse proxy and set `GOMEET_SECURE_COOKIES=true`; do not expose plain HTTP directly to users.
- Set `GOMEET_TRUSTED_PROXY_CIDRS` to the exact address/CIDR of each immediate reverse proxy peer. GoMeet accepts `X-Forwarded-For` only from those peers.
- Treat `GOMEET_PUBLIC_URL` as the single canonical origin for one instance. Redirect domain aliases at the proxy; per-workspace custom domains are not supported.
- Configure SMTP host, port, and from before relying on booking, cancellation, guest, or payment notifications. Supply username and password together when authentication is required, and keep `GOMEET_SMTP_REQUIRE_TLS=true` in production.
- Keep the pending paid booking expiry worker enabled. `GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL` defaults to `1m` and must be positive in production.
- Back up the SQLite database together with its `-wal` and `-shm` files, or use SQLite's online backup flow while the app is running.
- Keep Cloudflare or another edge proxy/WAF in front of the service for bot protection, authoritative rate limits, and origin shielding. GoMeet's in-process limiter provides a second layer using trusted forwarded client addresses.
- Treat booking manage/cancel/reschedule URLs and guest decline URLs as bearer-token links. Anyone with the link can use that action, so only send them over trusted email and HTTPS.
- Define and publish a short beta personal-data retention period, collect only needed fields, handle deletion requests manually, and expire affected backups on the same documented schedule; GoMeet does not automate retention or deletion.
- Paid bookings currently use the manual provider only. Payment is not verified automatically; an authenticated admin must confirm payment before the booking becomes paid/confirmed.
- Payment audit history is stored append-only in `payment_events`. It records reference submissions, manual confirmation attempts, confirmation success/failure, pending-hold cancellation, and expiry. Authenticated admin/workspace actions include the actor UID/email when available.
- Pending payment holds expire through the background worker. Relevant pages and APIs also expire stale pending holds opportunistically as a backup.
- Calendar sync accepts external iCal URLs, blocks localhost/private/link-local targets, rejects hosts whose DNS resolves to private or link-local IPs, re-checks redirects, and uses bounded HTTP and recurrence expansion. It is still outbound network access, so keep egress and SSRF controls at the host/proxy layer too.

Release checklist:

- Use `docs/RELEASE.md` for release evidence and first-RC tag guidance. Start RC tagging only after full release evidence passes for the exact commit; use the final `v1.0.0` tag only after RC evidence is accepted.
- Run `go test ./...`.
- Run the HTTP E2E smoke test: `go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1`.
- Run syntax checks: `sh -n scripts/docker-smoke.sh` and `node --check scripts/browser-smoke.mjs`.
- Run the optional htmx/Alpine browser smoke when Chrome is available: `GOMEET_ENV=development node scripts/browser-smoke.mjs`. If Chrome is unavailable, use `docs/BROWSER_SMOKE.md` manually.
- Run a Docker smoke with `GOMEET_ENV=development scripts/docker-smoke.sh`.
- Verify the paid booking flow, including manual payment instructions and authenticated admin payment confirmation.
- Verify pending paid booking expiry releases the held slot.
- Verify SQLite backup and restore for the target deployment path.
- Verify SMTP configuration and send a test email.
- Confirm the browser smoke no-CDN check passes: htmx, Alpine, CSS, and workspace assets load from the GoMeet origin only.
- Confirm `GOMEET_PUBLIC_URL` is the public HTTPS origin.
- Confirm `GOMEET_SECURE_COOKIES=true` when users access the service over HTTPS.

Known limitations:

- Payments are manual by design for private beta. GoMeet can hold a slot, show payment instructions, collect a customer reference, and let an authenticated admin confirm payment, but it does not verify bank transfer, cash, invoice, BLIK, card, or other external settlement automatically.
- Confirmed bookings can be added to each host's calendar through Google Calendar (`docs/GOOGLE_CALENDAR.md`), any CalDAV calendar such as iCloud, Fastmail, or Nextcloud, or calendar invites in booking emails (`docs/CALDAV_AND_INVITES.md`).
- Calendar busy-time sync uses private iCal URLs rather than live OAuth calendar integration. Enabled sources sync automatically every `GOMEET_CALENDAR_SYNC_INTERVAL` (`15m` by default), with manual Sync now controls for immediate verification. It expands a bounded recurrence subset inside the sync range; unsupported RRULE parts are rejected with clear sync errors. `/admin/status` reports worker health and sources that never synced successfully, failed most recently, or are older than `GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD` (`24h` by default).
- There is no Playwright/Selenium/Cypress suite; use the dependency-free Chrome smoke runner when Chrome is available, or the manual checklist in `docs/BROWSER_SMOKE.md`.

In development, create the first admin either in the browser at `/setup` or from the CLI. In production, run the CLI command before proxy or DNS exposure because `/setup` is disabled. Generate a unique strong password with a password manager, replace the placeholder, and do not use it literally:

```bash
go run ./cmd/gomeet bootstrap-admin -email admin@example.com -name Admin -password '<generated-strong-password>'
```

After an admin exists, `/setup` is disabled. Sign in at `/login` to manage workspaces and admin endpoints.

With the deployed binary, reset an existing admin password from a trusted operator shell with `gomeet reset-password -email EMAIL -password PASSWORD`. Use a newly generated unique password; command-line arguments may be recorded in shell history or visible to local processes.

## First 15 Minutes After Install

Use `/admin/status` as the guided first-run checklist. The default workspace also shows the workspace-specific pieces.

- Set `GOMEET_PUBLIC_URL` to the public HTTPS origin, then restart GoMeet so email links use the real booking site.
- Put GoMeet behind HTTPS and set `GOMEET_SECURE_COOKIES=true` before real users sign in.
- Configure SMTP, create a short test event, and make one test booking to confirm the invitee confirmation email arrives.
- Open `/app/pages/default/workspace`, create the first event, and verify the public booking page opens with the right name, timezone, and instructions.
- Copy the public booking URL from the event card, open it in a signed-out/private browser, and book one test slot as an invitee.
- Add and enable an iCal source in the workspace calendar sync panel if external busy time should block availability, then use `Sync now` to verify it immediately. Google Calendar can use **Integrate calendar → Secret address in iCal format**; treat that URL as a password.
- If any event is paid, book a paid test slot, submit a payment reference as the invitee, and confirm the manual payment from the booking detail page.
- Return to `/admin/status`; the first-run checklist should show what is done and what still needs operator verification.

State-changing browser/admin requests require a same-origin `Origin` or `Referer` header. If `Origin` is present it must match scheme and host; `Referer` is only used when `Origin` is absent. Browser forms set this automatically; curl examples include `Origin: http://localhost:8080` where needed.

Health checks:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

`/healthz` is a lightweight liveness check. `/readyz` verifies SQLite connectivity and that applied migrations are current. Use `/admin/status` after sign-in for richer operational signals: DB and migration readiness, unsafe production config warnings, email queue age/stale in-progress counts, last email success/failure by kind and recipient, worker freshness, paid holds, and calendar sync warnings/failures.

Create or replace an event type as admin on the default page:

```bash
curl -X PUT http://localhost:8080/admin/events/intro-call \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "name": "Intro Call",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "availability": [
        {"weekday": "Monday", "start": "09:00", "end": "11:00"}
      ],
      "exceptions": []
    }
  }'
```

Create or replace an event type on a named page. The `host_user_uid` identifies the user whose schedule blocks this event:

```bash
curl -X PUT http://localhost:8080/admin/pages/acme/events/intro-call \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "host_user_uid": "alice",
      "name": "Intro Call",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "availability": [
        {"weekday": "Monday", "start": "09:00", "end": "11:00"}
      ],
      "exceptions": []
    }
  }'
```

Paid event configuration can be added to either admin event payload:

```json
{
  "paid": true,
  "price_cents": 5000,
  "currency": "PLN",
  "payment_ttl_minutes": 15
}
```

List public slots for an event:

```bash
curl 'http://localhost:8080/events/intro-call/slots?date=2026-07-13'
```

List public slots for a page event:

```bash
curl 'http://localhost:8080/pages/acme/events/intro-call/slots?date=2026-07-13'
```

Open the public server-rendered booking page for a page event:

```bash
open 'http://localhost:8080/pages/acme/events/intro-call?date=2026-07-13'
```

The booking page uses these HTML routes while keeping the JSON API routes unchanged:

```text
GET  /pages/{pageSlug}/events/{eventSlug}
GET  /pages/{pageSlug}/events/{eventSlug}/booking-slots?date=YYYY-MM-DD
POST /pages/{pageSlug}/events/{eventSlug}/book
GET  /bookings/{uid}/success?token=<token>
```

Book a slot as a public visitor:

```bash
curl -X POST http://localhost:8080/events/intro-call/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "2026-07-13T09:00:00+02:00",
    "customer_name": "Ada Lovelace",
    "customer_email": "ada@example.com",
    "customer_phone": "+48123123123"
  }'
```

Book a page event as a public visitor:

```bash
curl -X POST http://localhost:8080/pages/acme/events/intro-call/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "2026-07-13T09:00:00+02:00",
    "customer_name": "Ada Lovelace",
    "customer_email": "ada@example.com",
    "customer_phone": "+48123123123"
  }'
```

Open the protected workspace UI for a page:

```bash
curl 'http://localhost:8080/app/pages/acme/workspace' \
  -b cookies.txt
```

Unauthenticated workspace requests redirect to `/login?next=...`.

The protected workspace can create and edit event links:

```text
GET  /app/pages/{pageSlug}/workspace/events/new
POST /app/pages/{pageSlug}/workspace/events
GET  /app/pages/{pageSlug}/workspace/events/{eventSlug}/edit
POST /app/pages/{pageSlug}/workspace/events/{eventSlug}
```

Scheduled meetings in the workspace can be viewed as upcoming, weekly, or monthly lists. They link to a booking detail page with customer notes, guests, relevant payment state for paid bookings, and cancel/confirm-payment actions. Admins can manage login users and page/workspace members at `/admin/users`. The workspace also includes an iCal sync panel for managing multiple named iCal sources and enabling or disabling automatic sync. Enabled sources sync in the background and retain Sync now controls for immediate verification. Calendar sync imports VEVENT busy windows and expands the supported iCal recurrence subset within the sync range. The workspace panel shows last sync, last successful sync, last failed sync, and stale/failure warnings.

### iCal Recurrence Support

Calendar sync supports this VEVENT recurrence subset:

- `RRULE:FREQ=DAILY`, `FREQ=WEEKLY`, and `FREQ=MONTHLY` with optional `COUNT`, `UNTIL`, and positive `INTERVAL`.
- Weekly `BYDAY` lists such as `BYDAY=MO,WE,FR`, including common Google-style `WKST` values.
- Repeated `EXDATE` properties and comma-separated `EXDATE` values.
- `RDATE` properties for additional busy occurrences.
- All-day recurring events using `VALUE=DATE`.
- Timezone-aware recurring events using IANA `TZID` values, preserving local wall-clock times across DST changes.

Unsupported RRULE parts, ordinal `BYDAY` values such as `1MO`, and `BYDAY` outside weekly recurrences are rejected during sync instead of being silently mis-expanded. Recurrence expansion is capped at 10000 generated occurrences per event to keep malicious or overly broad rules bounded.

The booking response includes a private `manage_url`. Use it to manage, cancel, or reschedule the booking. Cancellation and reschedule links require the private token:

```bash
curl 'http://localhost:8080/bookings/<uid>/manage?token=<token>'
curl -X POST 'http://localhost:8080/bookings/<uid>/cancel?token=<token>'
```

The public manage page offers reschedule for active bookings. Reschedule validates the new slot, preserves customer notes and guests, releases the old slot after the update succeeds, and sends a fresh confirmation notification when email is configured.

List bookings as admin:

```bash
curl 'http://localhost:8080/admin/bookings?start=2026-07-13T00:00:00Z&end=2026-07-14T00:00:00Z' \
  -b cookies.txt
```

Admin booking responses include `page_slug`, `host_user_uid`, `event_slug`, and `payment_status` so bookings can be traced back to the page, host, event type, and payment lifecycle.

List bookings for one page:

```bash
curl 'http://localhost:8080/admin/pages/acme/bookings?start=2026-07-13T00:00:00Z&end=2026-07-14T00:00:00Z' \
  -b cookies.txt
```

Force-cancel a booking as admin:

```bash
curl -X POST http://localhost:8080/admin/bookings/<uid>/cancel \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080'
```

Send a test email through the configured notifier:

```bash
curl -X POST http://localhost:8080/admin/email/test \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{"to":"ada@example.com"}'
```

Calendar busy sync is available through admin endpoints. A source can be synced from its configured iCal URL, or with inline iCal data for testing/development. Remote calendar fetch blocks localhost/private/link-local targets and uses a bounded HTTP client:

```bash
curl -X PUT http://localhost:8080/admin/users/alice/calendars/work \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://calendar.example.com/work.ics","enabled":true}'

curl -X POST http://localhost:8080/admin/users/alice/calendars/sync \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "source_name":"work",
    "from":"2026-07-13T00:00:00Z",
    "until":"2026-07-14T00:00:00Z"
  }'

curl -X POST http://localhost:8080/admin/users/alice/calendars/sync \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "source_name":"work",
    "from":"2026-07-13T00:00:00Z",
    "until":"2026-07-14T00:00:00Z",
    "ical":"BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:busy-1\nDTSTART:20260713T070000Z\nDTEND:20260713T073000Z\nSUMMARY:Busy\nEND:VEVENT\nEND:VCALENDAR"
  }'
```

Bookings support these lifecycle values:

```text
status: pending | confirmed | cancelled | expired
payment_status: none | pending | paid | failed | refunded
```

Confirmed bookings and pending bookings with a future `expires_at` block the host's schedule. Cancelled and expired bookings do not block slots. Expired pending payment holds are marked `expired` by the background worker. `GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL` controls the worker interval, defaults to `1m`, and accepts Go duration values such as `30s` or `5m`; production requires a positive value, while `0s` disables the worker in development. Relevant list/detail/confirmation paths also expire stale pending holds opportunistically as a backup.

The email worker stores queued deliveries and retries transient failures. Delivery is at-least-once: if SMTP accepts a message but GoMeet fails before marking the row `sent`, the stale row can be retried and the recipient may receive a duplicate. `GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT` controls when a delivery left `in_progress` by a crashed worker can be claimed again, defaults to `15m`, and accepts Go duration values such as `2m` or `30s`. `/admin/status` shows queue counts and the last sent and failed email results by kind and recipient.

Paid page-event bookings use the built-in manual provider for now. A paid booking starts as `pending` with `payment_status=pending` and receives a `checkout_url`. Event owners can add manual payment instructions; public booking and success pages show that the time is held pending host/admin confirmation. Manual confirmation is an admin/dev action and requires an authenticated admin session; public customers cannot self-confirm payment:

```bash
curl -X POST 'http://localhost:8080/payments/manual/<provider-id>/confirm' \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080'
```

API validation and persistence errors use a JSON envelope:

```json
{"error":{"code":"invalid_request","message":"...","status":400}}
```

Public booking/slot routes and admin routes have an in-process fixed-window rate limit. Booking creation through the public form and JSON endpoints shares a separate limit of 5 attempts per client and event path per hour; GET/page traffic does not consume that quota. Limiter entries expire and the in-memory key set is capped at 10,000. State-changing request bodies are limited to 64 KiB.

Set `GOMEET_TRUSTED_PROXY_CIDRS` to comma-separated CIDRs for the immediate reverse proxy peers. Only a trusted immediate peer can supply `X-Forwarded-For`; GoMeet scans that chain right-to-left, ignores malformed entries, and uses the first untrusted address. Requests from untrusted peers are always keyed from `RemoteAddr`, so they cannot spoof client identity with forwarding headers. Edge/WAF limits should still be treated as authoritative.

Run tests:

```bash
go test ./...
```

Format Go code:

```bash
gofmt -w <files>
```

Regenerate server-rendered templates after editing `.templ` files:

```bash
templ generate
```

## Engineering Rules

See `AGENTS.md` for the project coding rules. In short: write simple Go, keep behavior explicit, avoid premature optimization, and introduce abstractions only when they make the code easier to understand.
