# Release Checklist

Use this file as the release evidence template. Fill it in in a ticket, PR comment, or release note before tagging. Do not commit filled evidence unless the project intentionally wants an audit record in Git.

## RC Workflow

Use an explicit release-candidate tag before any final `v1.0.0` tag. The exact local workflow is:

```bash
git status --short
git log --oneline -10
scripts/collect-release-evidence.sh --all --release-version v1.0.0-rc.1
# Review .release-artifacts/release-evidence-*/summary.txt and copy the results into the ticket, PR comment, or release note.
git tag -a v1.0.0-rc.1 -m "GoMeet v1.0.0-rc.1"
git push origin v1.0.0-rc.1
```

Pushing `vX.Y.Z-rc.N` or `vX.Y.Z` runs `.github/workflows/release-candidate.yml`. It checks the tagged commit on `main`, uploads the evidence and exports the tested Linux/amd64 image. Only the separate publishing job can write packages and releases. It verifies the archive checksum and version, publishes a GitHub release with a downloadable image and SHA-256, then pushes the single-platform image to `ghcr.io/wojtekw92/gomeet:<tag>`. RCs are prereleases. Only stable tags update `latest`.

If the registry push fails, use **Re-run failed jobs** within seven days to reuse the same archive. The publisher verifies the existing release checksum before retrying. Manual dispatch runs checks only by default. To recover a tag that has no release, run **Release GoMeet** from `main`, enter the existing tag, and enable `publish_existing_tag`. This rebuilds and tests the tagged commit with the current workflow without moving the tag.

**First publication:** GitHub Container Registry packages start private. From [GoMeet package settings](https://github.com/users/wojtekw92/packages/container/gomeet/settings), select **Change visibility → Public**. Confirm that an anonymous pull works using an empty Docker configuration: `docker --config "$(mktemp -d)" pull ghcr.io/wojtekw92/gomeet:v1.0.0-rc.3`. Subsequent tags inherit package visibility.

For a local release rehearsal, set `GOMEET_RELEASE_IMAGE=gomeet:v1.0.0-rc.1` on the evidence command to keep the tested image under that tag. The script does not log in or push.

Guidance:

- Start RC tagging only after full release evidence passes for the exact commit being tagged.
- Use `v1.0.0-rc.1` for the first public release candidate unless the project chooses a different initial version before tagging.
- Use `v1.0.0-rc.2`, `v1.0.0-rc.3`, and so on for fixes after RC review.
- Use `v1.0.0` only after release evidence is complete and the RC has no known release-blocking issues.
- Do not tag from a dirty worktree. Tag the exact commit that passed CI and smoke evidence.
- If the evidence helper reports a dirty worktree or no commits, stop and fix that before tagging. Use override flags only for non-release dry runs.
- This document is guidance only; do not tag as part of baseline hygiene work.

## Local Evidence Helper

Use the local helper when you want command logs collected into one ignored directory:

```bash
scripts/collect-release-evidence.sh
```

By default it writes to `.release-artifacts/release-evidence-<timestamp>/` and records environment details, `templ generate -check`, `go test ./...`, HTTP E2E smoke, Docker and scheduled-backup shell syntax, browser smoke JavaScript syntax when `node` is available, and its own shell syntax check. Every non-syntax run also builds a `gomeet-linux-<arch>` binary with `-trimpath`, embeds the selected version and exact HEAD SHA, verifies `gomeet version`, and writes a verified `.sha256` file. Docker-selected runs validate the combined Caddy Compose configuration and pinned Caddyfile before testing the exact candidate image. With `--backup`, the helper also runs `scripts/docker-smoke.sh --backup-restore` against that candidate and stores the SQLite backup artifact and SHA-256 file in the same ignored evidence directory. The directory is ignored by Git; copy relevant results into the ticket, PR comment, or release note instead of committing local evidence logs.

The helper records the selected mode and flags in `summary.txt`, plus the exact commit, branch, recent commits, and porcelain worktree status in `git-preflight.log`. It refuses normal evidence collection when the repository has no commits or the worktree is dirty. Only a clean, full `--all --release-version VERSION` run with a nonempty, non-`development` version can finish with `release evidence: PASS`. Syntax-only, partial, `--allow-dirty`, and `--allow-no-commits` runs are labeled `NOT RELEASE EVIDENCE`, even when their selected checks pass. A run without an explicit version derives `development-<short SHA>` or `development-no-commit`; that identity is never release evidence. Release versions may contain letters, numbers, dot, underscore, plus, and hyphen. For non-release dry runs only, override the Git guards explicitly:

```bash
scripts/collect-release-evidence.sh --allow-dirty
scripts/collect-release-evidence.sh --allow-no-commits
```

Optional slower checks are explicit:

```bash
scripts/collect-release-evidence.sh --govulncheck
scripts/collect-release-evidence.sh --race
scripts/collect-release-evidence.sh --docker
scripts/collect-release-evidence.sh --browser
scripts/collect-release-evidence.sh --backup
scripts/collect-release-evidence.sh --all --release-version v1.0.0-rc.1
```

`--backup` uses an isolated Docker Compose project and named volume. It exports a SQLite online backup to the host, records and verifies its SHA-256, removes the in-volume backup source, replaces the project data volume, imports the host artifact, runs `PRAGMA integrity_check` and `PRAGMA foreign_key_check`, then boots and verifies `/healthz`, `/readyz`, database presence, and previously-created smoke data.

When `--docker` or `--backup` is selected, the helper builds one uniquely tagged candidate image with the same version and exact HEAD SHA as the local binary. It verifies the image's `gomeet version` output and records the immutable image ID plus any available repository digest in `docker-candidate-identity.txt`. Every selected application and backup/restore smoke then sets `GOMEET_IMAGE` to that unique tag, disables Compose builds, and verifies each running service container uses the recorded candidate image ID. The backup drill keeps using the same image while replacing the data volume and booting the restored application. The helper does not delete the temporary candidate tag until all selected smokes finish, and it never falls back to a Compose rebuild if candidate identification fails. It does not push an image, create a Git tag, or push Git; the identity, version, build, smoke, and cleanup logs remain in the evidence directory.

For a fast local syntax-only collection, run:

```bash
scripts/collect-release-evidence.sh --syntax-only
```

When the worktree is intentionally dirty while testing script syntax, make that explicit:

```bash
scripts/collect-release-evidence.sh --syntax-only --allow-dirty
```

Set `GOMEET_RELEASE_ARTIFACT_ROOT` or pass `--artifact-root DIR` to write to a different ignored/local directory.

## Immutable Deployment Artifacts

Deploy the artifact whose identity was verified, not a mutable branch checkout or reusable image tag.

For a binary deployment, transfer both `gomeet-linux-<arch>` and its adjacent `.sha256` file, then verify them on the target before replacing the service binary:

```bash
sha256sum -c gomeet-linux-amd64.sha256
./gomeet-linux-amd64 version
```

The version output must exactly match `summary.txt`, including the full commit SHA.

For a container deployment, publish through the project's controlled registry process, record the resulting repository digest, and deploy `registry.example/gomeet@sha256:<digest>`. Do not deploy a reusable tag such as `latest`, `local`, or an RC name by itself. The evidence helper intentionally does not push images.

Before either deployment path, preserve the previous known-good checksummed binary or deployed image digest and verify it remains retrievable. A release is not ready to deploy without that previous immutable artifact and an operator rollback command sequence.

## Required Evidence

Release:

- Version/tag candidate:
- Commit SHA:
- Local binary path/SHA-256 and exact `version` output:
- Candidate image ID/repository digest and exact `version` output, when Docker is selected:
- Release owner:
- Date/time and timezone:
- Deployment target:
- Expected public URL:

Environment:

- Go version: `go version`
- Node version, if browser smoke is used: `node --version`
- Docker version, if Docker smoke is used: `docker version`
- govulncheck version, if run locally: `govulncheck -version`
- OS/architecture:
- Browser/Chrome path and version, if browser smoke is used:

CI:

- GitHub Actions workflow:
- Run URL:
- Result:
- Artifacts/logs reviewed: `govulncheck-log`, `docker-smoke-logs`, `browser-smoke-logs`, `race-tests-log`, as applicable.

Manual GitHub Actions gates:

- Start `CI` with `workflow_dispatch` and `run_docker_smoke=true` for full Docker release smoke.
- Start `CI` with `workflow_dispatch` and `run_browser_smoke=true` for Chrome browser smoke when browser behavior or packaging changed.
- Start `CI` with `workflow_dispatch` and `run_race_tests=true` for the slower race suite when concurrency-sensitive code changed.
- Weekly scheduled CI runs the race suite outside normal PR CI.

Commands and results:

```text
scripts/collect-release-evidence.sh --all --release-version v1.0.0-rc.1
result:

go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate -check
result:

go test ./...
result:

go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1
result:

govulncheck ./...
result:

go test -race ./...
result:

sh -n scripts/docker-smoke.sh
result:

node --check scripts/browser-smoke.mjs
result:

scripts/docker-smoke.sh
result:

scripts/docker-smoke.sh --backup-restore
result:

node scripts/browser-smoke.mjs
result:

manual backup/restore commands from docs/PRODUCTION.md, when target deployment differs from Compose
result:
```

Use local commands above when they are faster to collect, or record the GitHub Actions run URL and uploaded log artifact name instead. `go test -race ./...`, full Docker smoke, and Chrome browser smoke are intentionally manual or scheduled gates so normal PR CI stays fast and less flaky.

Smoke evidence:

- `/healthz` and `/readyz` responses:
- First admin bootstrap or existing admin verification:
- Public booking created:
- Success/manage page verified:
- Booked slot no longer offered:
- Restart/persistence verified:
- Browser no-CDN check verified for htmx, Alpine, CSS, and workspace assets:
- Paid booking/reference/admin confirmation flow verified, including customer/host notification evidence:
- Pending paid booking expiry releases held slot:

SMTP evidence:

- SMTP variables configured: `GOMEET_SMTP_HOST`, `GOMEET_SMTP_PORT`, `GOMEET_SMTP_FROM`, `GOMEET_SMTP_REQUIRE_TLS=true`, and auth values when required.
- Email worker variables reviewed: `GOMEET_EMAIL_WORKER_DISABLED`, `GOMEET_EMAIL_WORKER_INTERVAL`, `GOMEET_EMAIL_WORKER_BATCH_SIZE`, and `GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT`.
- Startup rejects partial SMTP configuration, if changed in this release:
- Test email command or UI action:
- Recipient received message:
- `/admin/status` email queue and last sent/failed delivery results checked:
- At-least-once email semantics reviewed with operators; duplicates after SMTP success plus app/DB failure are acceptable for this release:
- Provider logs checked for bounces/suppression:

Calendar sync evidence:

- `GOMEET_CALENDAR_SYNC_INTERVAL` and `GOMEET_CALENDAR_SYNC_FRESHNESS_THRESHOLD` reviewed.
- Calendar sync worker status, interval, last run, and freshness checked in `/admin/status`.
- One real public HTTPS iCal source completed `Sync now` successfully.
- Imported busy time removed the corresponding public booking slots.
- Automatic synchronization advanced the source's last successful sync without operator action.
- A restart triggered the startup synchronization run.
- One failing source was recorded without blocking another enabled source.

Backup and restore evidence:

- Backup method used: stopped file copy with `gomeet.db`, `gomeet.db-wal`, and `gomeet.db-shm`, or SQLite `.backup`.
- Scheduled Compose backups use `scripts/backup-compose.sh`; record the off-site destination and retention policy.
- Backup artifact path:
- Backup artifact SHA-256/path:
- Restore drill target:
- Pre-boot `PRAGMA integrity_check` and `PRAGMA foreign_key_check` results:
- Restore command/result:
- Post-restore `/healthz` result:
- Post-restore `/readyz` result:
- Post-restore data verification:

Rollback notes:

- Previous known-good version/tag:
- Previous checksummed binary or immutable image digest, verified available before deployment:
- Database rollback plan:
- Config rollback plan:
- Operator command sequence:
- Known irreversible migrations or data changes:

## Release Gate Checklist

- Working tree is clean except intentional release-note/evidence files.
- Evidence helper recorded the exact release commit and clean worktree status, or any override is documented as a non-release dry run.
- The local binary and, when selected, Docker candidate report the exact release version and full commit SHA recorded in evidence.
- The release binary SHA-256 and candidate image ID/repository digest are recorded.
- CI is green for the exact release commit.
- `govulncheck ./...` passes in GitHub Actions or locally, with logs recorded.
- Required commands above pass or have documented, accepted exceptions.
- Docker smoke passes for Docker/package changes.
- Browser smoke or manual browser checklist is complete.
- Race tests pass for concurrency-sensitive changes, either from the scheduled run, manual workflow dispatch, or local `go test -race ./...`.
- SMTP test email is delivered in the target environment.
- Backup and restore have been verified for the target deployment path.
- Rollback notes are written and reviewed, and the previous checksummed binary or immutable image digest is available.
- `GOMEET_PUBLIC_URL` is the public HTTPS origin.
- `GOMEET_SECURE_COOKIES=true` when users access the service over HTTPS.
- Additional hostnames redirect to the canonical `GOMEET_PUBLIC_URL`; one instance is not served as multiple active canonical domains.
- `GOMEET_TRUSTED_PROXY_CIDRS` matches the deployed immediate proxy peers, and authoritative reverse-proxy per-client rate limiting is configured.
