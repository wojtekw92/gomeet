# GoMeet Handover

This document is the current engineering and deployment handover. Stable product and architecture rules remain in `CONTEXT.md`; release procedures remain in `docs/RELEASE.md`.

## Current Baseline

- Snapshot date: 2026-08-05.
- Branch: `master`.
- Production-hardening commit: `41a787e89234504ad5be3559e165de620337d46f` (`Harden GoMeet for production release`).
- Expected SQLite schema version: `26` (raised after the baseline commit by Google Calendar write-back).
- Selected deployment path: one GoMeet container and one SQLite database through Docker Compose, with Caddy from `compose.caddy.yaml` as the HTTPS edge.
- Intended first release candidate version: `v1.0.0-rc.1`.
- No release tag has been created.
- No Git remote is currently configured, so the release workflow cannot be pushed or run remotely yet.

## Release Evidence

The clean full local evidence run for commit `41a787e89234504ad5be3559e165de620337d46f` passed:

- Summary: `.release-artifacts/release-evidence-20260729-110608/summary.txt`.
- Classification: clean full `--all` release evidence candidate.
- Release version: `v1.0.0-rc.1`.
- Linux binary SHA-256: `4dce4610b516df54b99935e08949b1193d56fa7de73ea37bdcdd8f599c502c57`.
- Local candidate image ID: `sha256:5041b00cf0c21115673b3a250ebc9c66d78b44b769e5ad7bf2a4bf4a166528d4`.
- Result: `release evidence: PASS`.

The evidence covered generated templates, unit and HTTP E2E tests, race tests, `govulncheck`, browser smoke, the exact candidate Docker image, Caddy Compose/config validation, and backup/restore into a fresh volume. The candidate image was local-only and its temporary tag was removed; it has no deployable registry digest.

Local evidence artifacts are ignored by Git and may not exist on another workstation. Copy the summary and required logs to the release ticket or release notes before depending on them as an audit record.

Any new commit, including a documentation-only commit, changes the exact SHA being released. Rerun `scripts/collect-release-evidence.sh --all --release-version v1.0.0-rc.1` from a clean worktree before tagging that newer commit.

## Production Readiness Boundary

The repository is ready as a controlled, low-volume release candidate. It is not ready to expose to real users until the target environment supplies and verifies:

- A public domain, DNS, and ACME contact email.
- SMTP credentials for a server that advertises STARTTLS; implicit TLS-only SMTP on port 465 is unsupported.
- A configured Git remote and green CI for the exact release commit.
- A published GoMeet image referenced by immutable repository digest.
- An off-site destination and retention policy for verified `.db` and `.sha256` backup pairs.
- Real HTTPS, SMTP delivery, external iCal automatic sync, booking, and restore rehearsals.
- CDN/WAF or equivalent authoritative bot and edge rate-limit protection before broad public exposure.

Production must bootstrap the first administrator with `gomeet bootstrap-admin` before Caddy or DNS exposes the service. `/setup` is disabled in production.

## Google Calendar Via iCal

Google Calendar can be used today without OAuth by adding its private iCal feed as a GoMeet calendar source:

1. In Google Calendar, open **Settings**, select the calendar under **Settings for my calendars**, and open **Integrate calendar**.
2. Copy **Secret address in iCal format**. Do not use a public address unless the calendar is intentionally public.
3. In the GoMeet workspace, open **Calendar sync**, add a named source such as `Google work`, paste the URL, enable it, and save.
4. Use **Sync now** and confirm imported busy time removes the corresponding public booking slots.
5. Confirm the source advances automatically after `GOMEET_CALENDAR_SYNC_INTERVAL`, normally `15m`, and check `/admin/status` for failures or staleness.

The integration is one-way and read-only. GoMeet imports busy windows but does not create, update, or delete Google Calendar events. Google Workspace administrators can disable private iCal addresses; supporting those accounts or two-way writes would require a separate Google OAuth and Calendar API integration.

Treat the secret iCal URL as a bearer credential. GoMeet stores the source URL and imported event UID, summary, start, and end values in SQLite, so protect database files and backups. If the URL or a backup leaks, reset the private address in Google Calendar and replace the source URL in GoMeet.

## Next Operator Sequence

1. Configure a Git remote, push the intended release commit, and make CI green.
2. Acquire the domain, DNS, SMTP credentials, registry, and off-site backup destination.
3. Build and publish the exact release image, record its repository digest, and set `GOMEET_IMAGE` to that digest.
4. Complete `.env` using `docs/PRODUCTION.md`, including the exact public URL, SMTP values, Caddy domain, ACME email, and trusted proxy address.
5. Bootstrap the first administrator before public exposure.
6. Start the Caddy Compose deployment and verify `/healthz`, `/readyz`, `/admin/status`, and `gomeet version`.
7. Run real free and paid booking rehearsals, receive an SMTP message, verify Google/private iCal automatic sync, and complete an off-site backup and restore drill.
8. Rerun clean exact-SHA release evidence if the intended tag commit differs from `41a787e89234504ad5be3559e165de620337d46f`.
9. Create and push `v1.0.0-rc.1` only after the target checks pass and tagging is explicitly approved.

## Key Files

- `CONTEXT.md`: durable product, architecture, and engineering context.
- `docs/PRODUCTION.md`: deployment, backup, restore, upgrade, security, and troubleshooting runbook.
- `docs/OPERATOR_GUIDE.md`: daily beta operation and calendar setup.
- `docs/RELEASE.md`: exact-candidate evidence and tagging procedure.
- `compose.yaml`: hardened GoMeet service.
- `compose.caddy.yaml`: supported Caddy edge topology.
- `deploy/Caddyfile`: canonical HTTPS proxy configuration.
- `scripts/backup-compose.sh`: verified scheduled SQLite backup command.
- `scripts/collect-release-evidence.sh`: clean exact-SHA release evidence gate.
- `.github/workflows/release-candidate.yml`: remote full release-candidate evidence workflow.
