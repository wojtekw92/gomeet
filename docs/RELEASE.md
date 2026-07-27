# Release Checklist

Use this file as the release evidence template. Fill it in in a ticket, PR comment, or release note before tagging. Do not commit filled evidence unless the project intentionally wants an audit record in Git.

## RC Workflow

Use an explicit release-candidate tag before any final `v1.0.0` tag. The exact local workflow is:

```bash
git status --short
git log --oneline -10
scripts/collect-release-evidence.sh --all
# Review .release-artifacts/release-evidence-*/summary.txt and copy the results into the ticket, PR comment, or release note.
git tag -a v1.0.0-rc.1 -m "GoMeet v1.0.0-rc.1"
git push origin v1.0.0-rc.1
```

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

By default it writes to `.release-artifacts/release-evidence-<timestamp>/` and records environment details, `go test ./...`, HTTP E2E smoke, Docker smoke shell syntax, browser smoke JavaScript syntax when `node` is available, and its own shell syntax check. With `--backup`, it also runs `scripts/docker-smoke.sh --backup-restore` and stores the SQLite backup artifact in the same ignored evidence directory. The directory is ignored by Git; copy relevant results into the ticket, PR comment, or release note instead of committing local evidence logs.

The helper records the exact commit, branch, recent commits, and porcelain worktree status in `git-preflight.log`. It refuses normal evidence collection when the repository has no commits or the worktree is dirty. For non-release dry runs only, override those guards explicitly:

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
scripts/collect-release-evidence.sh --all
```

`--backup` uses an isolated Docker Compose project and named volume. It creates a SQLite online backup, restores it into the test volume, and verifies `/healthz`, `/readyz`, database presence, and previously-created smoke data after restore.

For a fast local syntax-only collection, run:

```bash
scripts/collect-release-evidence.sh --syntax-only
```

When the worktree is intentionally dirty while testing script syntax, make that explicit:

```bash
scripts/collect-release-evidence.sh --syntax-only --allow-dirty
```

Set `GOMEET_RELEASE_ARTIFACT_ROOT` or pass `--artifact-root DIR` to write to a different ignored/local directory.

## Required Evidence

Release:

- Version/tag candidate:
- Commit SHA:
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
scripts/collect-release-evidence.sh --all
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

- SMTP variables configured: `GOMEET_SMTP_HOST`, `GOMEET_SMTP_PORT`, `GOMEET_SMTP_FROM`, and auth values when required.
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
- Backup artifact path:
- Restore drill target:
- Restore command/result:
- Post-restore `/healthz` result:
- Post-restore `/readyz` result:
- Post-restore data verification:

Rollback notes:

- Previous known-good version/tag:
- Previous artifact/image:
- Database rollback plan:
- Config rollback plan:
- Operator command sequence:
- Known irreversible migrations or data changes:

## Release Gate Checklist

- Working tree is clean except intentional release-note/evidence files.
- Evidence helper recorded the exact release commit and clean worktree status, or any override is documented as a non-release dry run.
- CI is green for the exact release commit.
- `govulncheck ./...` passes in GitHub Actions or locally, with logs recorded.
- Required commands above pass or have documented, accepted exceptions.
- Docker smoke passes for Docker/package changes.
- Browser smoke or manual browser checklist is complete.
- Race tests pass for concurrency-sensitive changes, either from the scheduled run, manual workflow dispatch, or local `go test -race ./...`.
- SMTP test email is delivered in the target environment.
- Backup and restore have been verified for the target deployment path.
- Rollback notes are written and reviewed.
- `GOMEET_PUBLIC_URL` is the public HTTPS origin.
- `GOMEET_SECURE_COOKIES=true` when users access the service over HTTPS.
- Additional hostnames redirect to the canonical `GOMEET_PUBLIC_URL`; one instance is not served as multiple active canonical domains.
- Reverse-proxy per-client rate limiting is configured because the in-process limiter sees the proxy address.
