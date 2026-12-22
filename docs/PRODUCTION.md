# Production Operations

This guide is for running GoMeet as a small production service. Keep the app private behind an HTTPS reverse proxy and put bot/WAF protection at the edge.

## Single-server quick start

For a fresh install with Docker Compose and Caddy, run these steps from the repository root. Use one GoMeet instance and the bundled SQLite volume.

**Prebuilt image (Linux/amd64):** use the matching Git tag for the Compose files. In step 1 set `GOMEET_IMAGE=ghcr.io/wojtekw92/gomeet:v1.0.0-rc.3` or the digest from the [release](https://github.com/wojtekw92/gomeet/releases/tag/v1.0.0-rc.3). In step 2 replace `docker compose build gomeet` with `docker compose pull gomeet`. To deploy from the release archive instead, verify its SHA-256, run `docker load -i gomeet-linux-amd64.docker.tar.gz`, set `GOMEET_IMAGE=gomeet:v1.0.0-rc.3`, and skip both the build and pull.

1. If `.env` does not exist, run `install -m 0600 .env.example .env`. Set `GOMEET_DOMAIN` (hostname only), `GOMEET_PUBLIC_URL` (`https://` plus that hostname), `ACME_EMAIL`, and your SMTP settings (STARTTLS). Keep the example's Caddy proxy address. Use the local image tag when building from source.
2. In Bash, build and create the first admin before opening the site. Replace the email below. Keep the password in your password manager.

```bash
export COMPOSE_FILE=compose.yaml:compose.caddy.yaml
docker compose config --quiet
docker compose build gomeet
read -rs -p 'Admin password: ' admin_password
docker compose run --rm gomeet bootstrap-admin -email admin@example.com -name Admin -password "$admin_password"
unset admin_password
```

3. After bootstrap succeeds, point DNS at this server and allow inbound TCP 80 and 443. In the same shell run `docker compose up -d --no-build` and `docker compose ps`. Check `curl -fsS https://meet.example.com/readyz` using your actual hostname. Use the same `COMPOSE_FILE` for subsequent operations.
4. Sign in, create one free event, and add your busy calendar. Verify an existing busy time disappears after sync. [Google write-back](GOOGLE_CALENDAR.md) is separate from busy-time import. Book from a phone with a second email address, check both inboxes, reschedule, then cancel and check the slot reopens. Schedule [backups](#sqlite-backup-and-restore) with `scripts/backup-compose.sh` and keep a copy off the server.
5. Before switching links, stop taking new bookings through the old scheduler and verify its upcoming bookings still block time in GoMeet. Keep the old service available for managing those appointments.

## Docker Compose Deployment Path

Docker Compose is the supported container deployment path. It builds the app image locally, runs one GoMeet instance, stores SQLite data in a named volume mounted at `/data`, and binds the service to localhost for a reverse proxy.

Prepare configuration:

```bash
install -m 0600 .env.example .env
$EDITOR .env
```

The `.env` file contains SMTP credentials. Keep it owned by the deployment operator and mode `0600`; do not create it with a permissive default umask or commit it.

Minimum production values:

```env
GOMEET_ENV=production
GOMEET_ADDR=:8080
GOMEET_DB_PATH=/data/gomeet.db
GOMEET_HTTP_PORT=8080
GOMEET_PUBLIC_URL=https://meet.example.com
GOMEET_SECURE_COOKIES=true
GOMEET_HTTP_SETUP_ENABLED=false
GOMEET_TRUSTED_PROXY_CIDRS=172.18.0.1/32
GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL=1m
GOMEET_EMAIL_WORKER_DISABLED=false
GOMEET_EMAIL_WORKER_INTERVAL=30s
GOMEET_EMAIL_WORKER_BATCH_SIZE=10
GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT=15m
GOMEET_CALENDAR_SYNC_INTERVAL=15m
GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD=24h

GOMEET_SMTP_HOST=smtp.example.com
GOMEET_SMTP_PORT=587
GOMEET_SMTP_USERNAME=user
GOMEET_SMTP_PASSWORD=secret
GOMEET_SMTP_FROM="GoMeet <noreply@example.com>"
GOMEET_SMTP_REQUIRE_TLS=true
```

Production startup rejects enabled browser setup, disabled SMTP STARTTLS, a non-HTTPS or non-origin `GOMEET_PUBLIC_URL`, insecure cookies, an empty or invalid `GOMEET_TRUSTED_PROXY_CIDRS`, missing SMTP, a disabled or non-positive email worker interval, and a non-positive paid booking expiry interval. Boolean settings accept only `true` or `false`. SMTP username and password are optional for unauthenticated servers, but must be supplied together when used. `GOMEET_EMAIL_WORKER_BATCH_SIZE` must be between `1` and `100`.

`GOMEET_TRUSTED_PROXY_CIDRS` is a comma-separated list for immediate reverse proxy peers, not arbitrary client networks. Replace the example with the exact Docker bridge gateway `/32`, proxy container address/CIDR, or other private proxy-network CIDR used by the deployment. Trusting a broader network allows any host on that network to supply forwarding headers.

Build the image and bootstrap the first admin before configuring the public reverse proxy or publishing DNS. `docker compose run` does not publish the service port:

```bash
docker compose build
docker compose run --rm gomeet bootstrap-admin -email admin@example.com -name Admin -password '<generated-strong-password>'
docker compose up -d
docker compose ps
curl http://127.0.0.1:8080/readyz
```

`compose.yaml` passes the app settings above into the container and publishes `127.0.0.1:${GOMEET_HTTP_PORT:-8080}:8080`. Leave `GOMEET_HTTP_PORT` unset for the default local port, or set it only when you need a different host port for smoke testing or local reverse-proxy layouts.

The lightweight Docker release smoke gate is:

```bash
GOMEET_ENV=development scripts/docker-smoke.sh
```

It uses an isolated Compose project and named volume, maps host port `18080` by default, waits for the Compose healthcheck to become `healthy`, verifies `/healthz` and `/readyz`, and checks that `/data/gomeet.db` exists. It then bootstraps the first admin, creates an event, books a public slot, verifies the success/manage pages and that the slot is no longer offered, creates a paid hold, submits a payment reference, confirms payment through the authenticated workspace admin path, and verifies customer/host notifications are queued. SMTP is intentionally absent in this isolated smoke, so the worker remains disabled and queued messages are preserved rather than falsely marked sent. It restarts the service and verifies both the database-backed workflow state and a marker file in `/data` survived. The script removes the isolated project volume on exit and prints Compose status/logs on failure.

By default the standalone smoke builds locally through Compose. To test an already-built candidate without rebuilding, supply its tag and immutable local image ID explicitly:

```bash
GOMEET_SMOKE_PREBUILT_IMAGE=1 \
GOMEET_IMAGE=gomeet:release-candidate-example \
GOMEET_SMOKE_EXPECTED_IMAGE_ID=sha256:<image-id> \
scripts/docker-smoke.sh
```

Prebuilt mode requires all three variables, passes `--no-build` to Compose, verifies the tag still resolves to the expected ID before container creation, and verifies the running service container image ID after initial startup and restart. `scripts/collect-release-evidence.sh --docker` supplies these values automatically for its uniquely tagged candidate.

For release backup/restore evidence on the Compose deployment path, run:

```bash
GOMEET_ENV=development scripts/docker-smoke.sh --backup-restore
```

This mode uses an isolated Compose project and volume, creates a SQLite online backup from the running container, exports it to the host, records and verifies its SHA-256, removes the in-volume backup source, and deletes only that isolated project's containers and volume. It then creates a fresh replacement project volume, imports the exported host artifact, runs `PRAGMA integrity_check` and `PRAGMA foreign_key_check` before boot, and verifies `/healthz`, `/readyz`, `/data/gomeet.db`, and the smoke-created booking/admin data after restore. In prebuilt mode, the restore helpers recheck `GOMEET_IMAGE` against the expected ID and the restored service boot must report that same image ID. Set `GOMEET_SMOKE_ARTIFACT_DIR=.release-artifacts/<name>` to keep `gomeet-smoke-backup.db` and `gomeet-smoke-backup.db.sha256`; `.release-artifacts/` and SQLite database files are ignored by Git.

The compose file publishes only on `127.0.0.1`, so GoMeet is not exposed directly on all interfaces. Keep it behind an HTTPS reverse proxy.

### Caddy Compose Edge

For the supported Docker Compose and Caddy layout, set `GOMEET_DOMAIN`, `ACME_EMAIL`, `GOMEET_PUBLIC_URL`, and an immutable `GOMEET_IMAGE` tag or digest in `.env`. Keep `GOMEET_TRUSTED_PROXY_CIDRS=172.30.0.10/32`; `compose.caddy.yaml` assigns that exact address to Caddy on the private `172.30.0.0/24` edge network.

Start the exact release image without rebuilding source on the host:

```bash
docker compose -f compose.yaml -f compose.caddy.yaml pull
docker compose -f compose.yaml -f compose.caddy.yaml up -d --no-build
docker compose -f compose.yaml -f compose.caddy.yaml ps
curl -I "https://${GOMEET_DOMAIN}/healthz"
curl -fsS "https://${GOMEET_DOMAIN}/readyz"
```

`deploy/Caddyfile` redirects HTTP to the canonical HTTPS host, emits HSTS and defensive headers, limits request bodies, and proxies only over the private Compose network. Its JSON access logs omit request URIs and request/response headers to keep private links out of access logs. Add separate redirect-only site blocks for every alias domain. Stock Caddy does not provide authoritative bot challenges or sophisticated per-client rate limiting; put a CDN/WAF in front or use a reviewed Caddy rate-limit build before broad public exposure.

## Systemd Deployment Path

Build one Linux binary and run it under systemd:

```bash
go test ./...
go build -o gomeet ./cmd/gomeet
sudo useradd --system --home /var/lib/gomeet --shell /usr/sbin/nologin gomeet
sudo install -d -o root -g root -m 0755 /opt/gomeet
sudo install -d -o gomeet -g gomeet -m 0700 /var/lib/gomeet
sudo install -d -o root -g root -m 0700 /etc/gomeet
sudo install -o root -g root -m 0755 gomeet /opt/gomeet/gomeet
sudo install -o root -g root -m 0600 /dev/null /etc/gomeet/gomeet.env
sudoedit /etc/gomeet/gomeet.env
```

Environment file contents for `/etc/gomeet/gomeet.env`:

```env
GOMEET_ENV=production
GOMEET_ADDR=127.0.0.1:8080
GOMEET_DB_PATH=/var/lib/gomeet/gomeet.db
GOMEET_PUBLIC_URL=https://meet.example.com
GOMEET_SECURE_COOKIES=true
GOMEET_HTTP_SETUP_ENABLED=false
GOMEET_TRUSTED_PROXY_CIDRS=127.0.0.1/32
GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL=1m
GOMEET_EMAIL_WORKER_DISABLED=false
GOMEET_EMAIL_WORKER_INTERVAL=30s
GOMEET_EMAIL_WORKER_BATCH_SIZE=10
GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT=15m
GOMEET_CALENDAR_SYNC_INTERVAL=15m
GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD=24h

GOMEET_SMTP_HOST=smtp.example.com
GOMEET_SMTP_PORT=587
GOMEET_SMTP_USERNAME=user
GOMEET_SMTP_PASSWORD=secret
GOMEET_SMTP_FROM="GoMeet <noreply@example.com>"
GOMEET_SMTP_REQUIRE_TLS=true
```

Systemd unit, for example `/etc/systemd/system/gomeet.service`:

```ini
[Unit]
Description=GoMeet
After=network-online.target
Wants=network-online.target

[Service]
User=gomeet
Group=gomeet
UMask=0077
EnvironmentFile=/etc/gomeet/gomeet.env
ExecStart=/opt/gomeet/gomeet
WorkingDirectory=/var/lib/gomeet
Restart=on-failure
RestartSec=5s
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ReadWritePaths=/var/lib/gomeet

[Install]
WantedBy=multi-user.target
```

Before enabling the public reverse proxy or publishing DNS, load the production environment from a trusted root shell and run `gomeet bootstrap-admin` as the `gomeet` user against `/var/lib/gomeet/gomeet.db`. Then start and verify the local-only service:

```bash
sudo sh -c 'set -a; . /etc/gomeet/gomeet.env; set +a; cd /var/lib/gomeet; exec runuser -u gomeet -- /opt/gomeet/gomeet bootstrap-admin -email admin@example.com -name Admin -password "$1"' sh '<generated-strong-password>'
sudo systemctl daemon-reload
sudo systemctl enable --now gomeet
curl http://127.0.0.1:8080/healthz
curl http://127.0.0.1:8080/readyz
```

Use `/healthz` for lightweight process liveness. Use `/readyz` for readiness; it returns ready only when SQLite responds and migrations are at the expected version. After sign-in, `/admin/status` shows DB and migration readiness, unsafe production config warnings, email queue age/stale in-progress counts, last email success/failure by kind and recipient, worker freshness, paid holds, and calendar sync warnings/failures.

Reset an existing admin password from a trusted operator shell with `gomeet reset-password -email EMAIL -password PASSWORD`. Replace `PASSWORD` with a newly generated unique password; command-line arguments may be recorded in shell history or visible to local processes.

## HTTPS Reverse Proxy

GoMeet should listen on localhost. Terminate HTTPS at a reverse proxy and set the public URL, secure-cookie, and trusted-proxy settings:

```env
GOMEET_PUBLIC_URL=https://meet.example.com
GOMEET_SECURE_COOKIES=true
GOMEET_TRUSTED_PROXY_CIDRS=127.0.0.1/32
```

Caddy example:

```caddyfile
meet.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Traefik labels for a container-network deployment:

```yaml
labels:
  - traefik.enable=true
  - traefik.http.routers.gomeet.rule=Host(`meet.example.com`)
  - traefik.http.routers.gomeet.entrypoints=websecure
  - traefik.http.routers.gomeet.tls=true
  - traefik.http.routers.gomeet.tls.certresolver=letsencrypt
  - traefik.http.services.gomeet.loadbalancer.server.port=8080
```

Put Traefik and GoMeet on the same private Docker network and proxy to the container port. Traefik preserves the original `Host` by default. Set `GOMEET_TRUSTED_PROXY_CIDRS` to the Traefik peer address or dedicated private proxy-network CIDR. GoMeet uses `X-Forwarded-For` only when the immediate `RemoteAddr` peer is trusted, scans the chain right-to-left, ignores malformed entries, and selects the first untrusted address. It does not use `X-Forwarded-Proto`, so `GOMEET_PUBLIC_URL` remains required behind TLS termination.

The same upstream works for Docker Compose because `compose.yaml` binds the container port to `127.0.0.1:8080` on the host. If the reverse proxy runs in another container network, do not publish the app publicly; put both services on a private Docker network and proxy to `http://gomeet:8080` instead.

`GOMEET_PUBLIC_URL` is used in email links such as booking manage/cancel URLs. If it is wrong, customers receive broken or non-HTTPS links. `GOMEET_SECURE_COOKIES=true` marks session cookies as HTTPS-only; enable it whenever users access the service over HTTPS.

One GoMeet instance supports one canonical public origin. Multiple workspaces use paths under that origin, not separate workspace domains. Redirect alias domains to `GOMEET_PUBLIC_URL`; do not serve one instance as several active canonical domains because origin checks, host-only session cookies, and generated links will be inconsistent. Use separate GoMeet instances and databases when independent domains must remain active.

## Email Delivery Worker

Booking, cancellation, guest, payment, and test emails are queued in SQLite during the request. The in-process worker sends queued messages through SMTP with a bounded 30 second timeout and retries failures later.

Production requires `GOMEET_SMTP_REQUIRE_TLS=true`. GoMeet checks for STARTTLS immediately after the SMTP greeting and fails before AUTH or MAIL if the server does not advertise it. Development may set this to `false` for a trusted local plaintext relay. STARTTLS uses TLS 1.2 or newer; implicit TLS-only SMTP on port `465` is not supported.

Email delivery is at-least-once, not exactly-once. The worker marks a row `in_progress`, sends through SMTP, then marks the row `sent`. If SMTP accepts the message but GoMeet crashes or cannot update SQLite before marking it sent, the stale `in_progress` row can be reclaimed and sent again. Operators should treat duplicate booking, cancellation, guest, payment, or test emails as possible during retry/crash recovery and use SMTP provider logs plus `/admin/status` when investigating.

Before sharing beta booking links, configure SMTP and make a real test booking from the public page. Confirm the invitee receives the booking email and that the manage link opens over the configured public HTTPS URL.

Configure the worker with:

- `GOMEET_EMAIL_WORKER_DISABLED=false` is required in production.
- `GOMEET_EMAIL_WORKER_INTERVAL=30s` controls polling frequency and must be positive in production.
- `GOMEET_EMAIL_WORKER_BATCH_SIZE=10` controls deliveries claimed per tick and must be between `1` and `100`.
- `GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT=15m` to reclaim sends left `in_progress` after a stale worker attempt.

The worker claims queued rows as `in_progress` before sending, so a running single GoMeet process does not send the same queued email twice from overlapping ticks. Worker logs include processed counts and errors. `/admin/status` shows queue counts, oldest pending/retryable/in-progress rows, stale in-progress count, and the last sent and failed delivery results by kind and recipient.

For paid events, run one full manual payment rehearsal: book from the public link, submit the payment reference from the manage page, open the workspace booking detail, and confirm payment as an authenticated admin. The booking is not fully paid until that admin confirmation succeeds.

## SQLite Backup And Restore

The database path is controlled by `GOMEET_DB_PATH`. With SQLite WAL mode, live database state may be split across:

```text
gomeet.db
gomeet.db-wal
gomeet.db-shm
```

Safe backup options:

- Stop GoMeet, then copy `gomeet.db`, `gomeet.db-wal`, and `gomeet.db-shm` together if the sidecar files exist.
- While GoMeet is running, prefer SQLite's online backup API via the `sqlite3` CLI:

```bash
sqlite3 /var/lib/gomeet/gomeet.db ".backup /backup/gomeet-$(date +%F-%H%M%S).db"
```

Avoid copying only `gomeet.db` while the app is running; recent transactions can be in the WAL file.

Restore checklist:

```bash
sudo systemctl stop gomeet
sudo install -o gomeet -g gomeet -m 0600 /backup/gomeet.db /var/lib/gomeet/gomeet.db
sudo rm -f /var/lib/gomeet/gomeet.db-wal /var/lib/gomeet/gomeet.db-shm
sudo systemctl start gomeet
curl http://127.0.0.1:8080/healthz
```

If restoring a cold file copy that includes WAL/SHM, restore all three files from the same backup point. If restoring a `.backup` output, restore only that single `.db` file and remove old WAL/SHM sidecars.

Docker Compose online backup example:

```bash
mkdir -p backups
docker compose exec gomeet sqlite3 /data/gomeet.db ".backup /data/gomeet-backup.db"
docker compose cp gomeet:/data/gomeet-backup.db "backups/gomeet-$(date +%F-%H%M%S).db"
docker compose exec gomeet rm -f /data/gomeet-backup.db
```

The supported scheduled backup command is:

```bash
GOMEET_BACKUP_DIR=/srv/gomeet/backups GOMEET_BACKUP_RETENTION_DAYS=14 scripts/backup-compose.sh
```

It uses SQLite online backup, restrictive permissions, integrity and foreign-key checks, a SHA-256 checksum, atomic host naming, and retention cleanup. Copy completed `.db` and `.sha256` pairs to encrypted off-site storage and monitor the command exit status.

After backup, verify the compose service is still healthy:

```bash
docker compose ps
curl http://127.0.0.1:${GOMEET_HTTP_PORT:-8080}/healthz
```

Docker Compose restore from a `.backup` output:

```bash
docker compose stop gomeet
backup_file=$(realpath backups/gomeet.db)
docker compose run --rm --no-deps -T --entrypoint sh -v "$backup_file:/restore/gomeet.db:ro" gomeet -c 'rm -f /data/gomeet.db /data/gomeet.db-wal /data/gomeet.db-shm && cp /restore/gomeet.db /data/gomeet.db && chmod 0600 /data/gomeet.db'
docker compose run --rm --no-deps -T --entrypoint sqlite3 gomeet /data/gomeet.db 'PRAGMA integrity_check; PRAGMA foreign_key_check;'
docker compose up -d
curl http://127.0.0.1:8080/readyz
```

After restore, also confirm the database is present inside the persisted volume:

```bash
docker compose exec gomeet test -s /data/gomeet.db
docker compose ps
```

Then verify readiness and data presence through the app:

```bash
curl http://127.0.0.1:${GOMEET_HTTP_PORT:-8080}/readyz
docker compose exec gomeet sqlite3 /data/gomeet.db 'select count(*) from bookings;'
```

For a non-production drill that exercises these steps without touching the live Compose project, use `GOMEET_ENV=development scripts/docker-smoke.sh --backup-restore`.

If you restore files copied while GoMeet was stopped, restore `gomeet.db`, `gomeet.db-wal`, and `gomeet.db-shm` together when the sidecar files exist.

## Docker Compose Upgrades

Before upgrading, take a backup and read any release notes for migration or configuration changes. GoMeet runs SQLite migrations during startup. A production release deployment must use an immutable registry digest or a checksummed release binary, and the previous immutable artifact must remain available for rollback before the upgrade starts.

For a digest-pinned Compose deployment, set `GOMEET_IMAGE` to the published repository digest recorded by the release process:

```bash
export GOMEET_IMAGE=registry.example/gomeet@sha256:<digest>
docker compose pull gomeet
docker compose up -d --no-build gomeet
docker compose exec gomeet gomeet version
docker compose ps
curl http://127.0.0.1:8080/healthz
```

The reported version and full commit SHA must exactly match the release evidence. Do not deploy `latest`, `gomeet:local`, or another reusable tag as the production release identity.

For a binary deployment, transfer the release binary and adjacent checksum file together. Verify both identity and content before installing or restarting it:

```bash
sha256sum -c gomeet-linux-amd64.sha256
./gomeet-linux-amd64 version
```

Keep the previous checksummed binary or previous deployed image digest until the new release and restore path are verified. Rollback must select that previous immutable artifact; rebuilding an old Git checkout or relying on a moved tag is not an acceptable rollback plan. Database rollback may also require restoring the pre-upgrade backup if the release introduced incompatible migrations.

Keep one running GoMeet instance per SQLite database. Do not scale the compose service horizontally against the same `/data/gomeet.db` file.

## Release Evidence Checklist

Use `docs/RELEASE.md` as the release evidence template before tagging an RC or final release. It includes the exact RC tag workflow, local helper commands, environment, results, rollback notes, smoke evidence, SMTP, and backup/restore evidence.

CI runs the non-flaky release gates on pushes to `main` and pull requests:

```bash
go test ./...
go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1
sh -n scripts/docker-smoke.sh
node --check scripts/browser-smoke.mjs
```

If `node` is unavailable, CI skips only the browser smoke syntax check. The browser smoke itself still requires Chrome/Chromium and remains a release evidence command instead of a required CI gate.

Record this evidence before tagging or deploying a release:

- For the first release candidate, use an explicit pre-release tag such as `v1.0.0-rc.1`; reserve `v1.0.0` for the final release after RC evidence is accepted. Do not tag from a dirty worktree.
- Run `scripts/collect-release-evidence.sh --all --release-version v1.0.0-rc.1` for RC evidence. It records selected flags, commit, branch, recent commits, clean/dirty worktree status, generated-template verification, the checksummed Linux binary identity, and Docker image identity. It refuses normal evidence collection when there are no commits, the worktree is dirty, or the explicit release version is empty or development-labeled. Only a clean full run can report `release evidence: PASS`.
- Use `scripts/collect-release-evidence.sh --syntax-only --allow-dirty` only for safe local script validation while release docs or scripts are still being edited.
- Confirm GitHub Actions `CI` is green for the release commit.
- Verify the collected binary and Docker candidate, when selected, report the requested version and exact full release commit SHA.
- Record the binary SHA-256 and deploy a registry image by repository digest, not a mutable tag.
- Confirm the previous checksummed binary or image digest is still available and record the rollback command before deployment.
- Run `go test ./...` locally if the release includes platform-specific changes.
- Run the HTTP E2E smoke test: `go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1`.
- Run the optional htmx/Alpine browser smoke when Chrome is available: `GOMEET_ENV=development node scripts/browser-smoke.mjs`. If Chrome is unavailable, use `docs/BROWSER_SMOKE.md` manually.
- Run the Docker smoke manually when Docker or packaging changed: `GOMEET_ENV=development scripts/docker-smoke.sh`. In GitHub Actions, start `CI` with `workflow_dispatch` and `run_docker_smoke=true`.
- Run the Compose backup/restore drill for release evidence: `GOMEET_ENV=development scripts/docker-smoke.sh --backup-restore` or `GOMEET_ENV=development scripts/collect-release-evidence.sh --backup`.
- Verify the paid booking flow, including manual payment instructions and authenticated admin payment confirmation.
- Verify pending paid booking expiry releases the held slot.
- Verify SQLite backup and restore for the target deployment path; for Compose releases, record the `--backup-restore` output or manual live-environment drill output.
- Verify SMTP configuration and send a test email.
- Confirm the browser smoke no-CDN check passes: htmx, Alpine, CSS, and workspace assets load from the GoMeet origin only.
- Confirm `GOMEET_PUBLIC_URL` is the public HTTPS origin.
- Confirm `GOMEET_SECURE_COOKIES=true` when users access the service over HTTPS.

## SMTP Troubleshooting

Email is no-op unless SMTP is fully configured. Partial SMTP configuration is rejected at startup.

Operational checks:

- Confirm `GOMEET_SMTP_HOST`, `GOMEET_SMTP_PORT`, and `GOMEET_SMTP_FROM` are set.
- If `GOMEET_SMTP_PASSWORD` is set, `GOMEET_SMTP_USERNAME` must also be set.
- Confirm `GOMEET_SMTP_REQUIRE_TLS=true` and use a provider that advertises STARTTLS on the configured port. Development-only local relays may set it to `false`. The sender does not support implicit TLS-only SMTP on port `465`.
- SMTP connections and protocol operations are bounded by a 30 second send timeout, or an earlier request or worker context deadline.
- Check `journalctl -u gomeet` for startup validation errors or `send smtp message` failures.
- Send a test email from an authenticated admin session:

```bash
curl -X POST https://meet.example.com/admin/email/test \
  -b cookies.txt \
  -H 'Origin: https://meet.example.com' \
  -H 'Content-Type: application/json' \
  -d '{"to":"ada@example.com"}'
```

If delivery succeeds from the app but messages do not arrive, check SPF/DKIM/DMARC, sender reputation, and provider suppression/bounce logs.

## Pending Payment Expiry Runbook

Paid bookings currently use the manual provider. A paid booking starts as `status=pending` and `payment_status=pending`; it blocks the slot until `expires_at`.

GoMeet starts a background worker that marks expired pending payment holds as `status=expired`. The interval is controlled by `GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL`, defaults to `1m`, and uses Go duration values such as `30s` or `5m`. Production requires a positive interval; `0s` disables the background worker only in development.

Relevant booking list/detail/confirmation paths also expire stale pending holds opportunistically. Treat this as a backup path, especially if the worker is disabled or delayed.

When investigating stale pending payments:

- Confirm the process is running and `GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL` is not set to `0s`.
- Check logs for `expire pending paid bookings` errors.
- Open the workspace bookings page or booking detail for the affected page to trigger opportunistic expiry checks.
- Ask the customer to open their manage/success link, or open it as an operator only if you already have the bearer manage link from a trusted source.
- Do not manually confirm payment after the hold expiry; the confirmation endpoint rejects expired holds.
- After expiry, the slot should be bookable again. Verify from the public slot list or booking page.

Useful states:

```text
status: pending | confirmed | cancelled | expired
payment_status: none | pending | paid | failed | refunded
```

## Security Model

Admin and workspace routes require an authenticated admin session and same-origin state-changing requests. Use HTTPS, secure cookies, strong admin passwords, and host-level access controls appropriate for your environment.

Booking manage/cancel/reschedule links and guest decline links are bearer-token URLs. Anyone with the full URL can use the linked action. Treat them like secrets:

- Only send links over HTTPS email paths.
- Do not paste links into shared tickets, logs, analytics, or chat rooms.
- Rotate by cancelling/rescheduling the booking if a link is exposed.
- Keep `GOMEET_PUBLIC_URL` on the HTTPS public origin so generated links never point at plain HTTP.

Public booking and slot routes are intentionally unauthenticated. Abuse mitigation should be layered:

- Keep Cloudflare or another edge proxy/WAF in front for bot challenges, IP reputation, and request filtering.
- Treat per-client edge rate limiting as authoritative. Configure `GOMEET_TRUSTED_PROXY_CIDRS` so GoMeet's bounded in-process limiter safely separates clients behind the immediate proxy; untrusted peers cannot spoof `X-Forwarded-For`.
- Public HTML and JSON booking creation endpoints share a limit of 5 attempts per client and event path per hour. GET/page traffic uses a separate quota.
- State-changing request bodies are limited to 64 KiB. Known oversized `Content-Length` values and oversized streamed/chunked bodies receive HTTP 413 before form or JSON handling can cause repository side effects.
- Expired fixed-window entries are pruned and the in-process limiter stores at most 10,000 active keys.
- Avoid exposing the origin directly; bind GoMeet to `127.0.0.1` or firewall the port.
- Monitor sudden spikes in booking attempts, test emails, or repeated slot scans.
- Use event availability, min notice, max future, and manual payment holds to reduce operational damage from unwanted bookings.

Calendar sync fetches external iCal URLs and blocks localhost/private/link-local targets, hosts whose DNS resolves to private/link-local IPs, redirects to blocked hosts, and private/link-local IPs returned at dial time. Responses are read through a bounded HTTP client. Recurrence expansion is capped per event. Still keep outbound egress controls at the host or network layer. Enabled sources sync once during startup and then every `GOMEET_CALENDAR_SYNC_INTERVAL`, default `15m`; set `0s` to disable the worker. Manual Sync now controls remain available. Check the workspace calendar panel and `/admin/status` for worker health, sources that have never synced successfully, recent failures, or stale successful imports.

- `GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD=24h` controls when an enabled calendar source is reported stale in `/admin/status`; it accepts Go duration values such as `6h` or `48h`.
- `GOMEET_CALENDAR_SYNC_INTERVAL=15m` controls the automatic worker and accepts Go duration values such as `5m` or `1h`; set `0s` to disable it.

For Google Calendar, use **Settings for my calendars → Integrate calendar → Secret address in iCal format**, then save that HTTPS URL as an enabled GoMeet source and run **Sync now**. Confirm a known Google event blocks the corresponding GoMeet slot and that the source later advances automatically. The feed is read-only; GoMeet does not write bookings back to Google Calendar. Google Workspace policy may disable private iCal addresses.

The secret Google iCal URL is a bearer credential. Calendar source URLs and imported event UID, summary, start, and end values are stored in SQLite and included in backups. Restrict access to the database, `.env`, logs, and backup destinations. Reset the private Google address and replace the GoMeet source URL if it is exposed.

## Beta Personal Data Retention

GoMeet does not automate personal-data retention or deletion. Collect only booking data needed for the beta, publish a short retention period, and regularly remove data that is no longer needed through a tested operator-controlled process. Handle deletion requests manually, record completion, and expire backups containing deleted data according to the same documented schedule.

## Known MVP Limitations

- Manual payment is the only payment provider; payment is not verified automatically.
- Pending payment expiry has a background worker, with opportunistic expiry as a backup when relevant pages and APIs are used.
- Calendar sync imports VEVENT busy windows from iCal sources and expands simple daily, weekly, and monthly RRULE recurrences within the sync range. More advanced recurrence rules are not supported.
- There is no Playwright/Selenium/Cypress suite; use the dependency-free Chrome smoke runner when Chrome is available, or the manual checklist in `docs/BROWSER_SMOKE.md`.
- Email delivery uses an at-least-once SQLite queue; retries or crash recovery can produce duplicate messages.
- SQLite is the production database; plan backups, restore drills, and single-writer deployment accordingly.
- In-process rate limiting trusts forwarded client addresses only from configured immediate proxy CIDRs; authoritative edge limits are still required.
- Docker Compose and systemd deployment paths are provided, but there is no separate migration orchestration; migrations run at app startup.
