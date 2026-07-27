# E2E Smoke Scaffold

This project does not carry Playwright, Selenium, Cypress, or another browser automation dependency. The Package 2 scaffold uses a Go `httptest` smoke test against the real app router and a disposable SQLite database.

Run the automated smoke check with one command:

```bash
go test ./internal/e2e -run TestPackage2HTTPSmoke -count=1
```

The test covers setup/login, event creation through authenticated admin HTTP, public booking, the booked slot disappearing, the public manage page, reschedule, old slot release, new slot blocking, cancellation, and final slot release.

Browser checks remain lightweight and dependency-free. Run `node scripts/browser-smoke.mjs` when Chrome is available, or use `docs/BROWSER_SMOKE.md` for manual release checks around local asset loading, public booking navigation, event editing and drag availability, workspace agenda/week/month views, workspace switching and context preservation, People/workspace access administration, and paid booking confirmation. Set `GOMEET_BROWSER_SCREENSHOT_DIR` to capture desktop and mobile review images; screenshots are artifacts for human inspection, not pixel-diff assertions.

For Docker release smoke, use:

```bash
scripts/docker-smoke.sh
```

The Docker smoke script builds through Compose, waits for the Compose healthcheck to report `healthy`, verifies `/healthz`, confirms the SQLite database exists under `/data`, recreates the service, and verifies a marker file survived in the named volume. It sets `GOMEET_PUBLIC_URL` to `https://smoke.public.test` by default so generated JSON booking links can be checked without requiring external DNS.

It also runs an HTTP application workflow against the container with `curl`: bootstrap the first admin through `/setup`, create a default-page event through the authenticated admin endpoint, render the public booking page, book a public slot through the form endpoint, verify the success and manage pages, verify the booked slot is no longer offered, create an admin-managed login user/workspace/member, save an iCal source from the workspace UI route, create a paid event, create a pending paid hold through the JSON booking endpoint, verify the absolute `manage_url` uses `GOMEET_PUBLIC_URL`, save a payment reference, restart the container, and verify the workflow state and named-volume marker persisted. Automated external iCal fetching still requires a real public test feed and is a release-environment rehearsal rather than part of the isolated Docker smoke.

Useful Docker smoke overrides:

```bash
GOMEET_SMOKE_PORT=18081 scripts/docker-smoke.sh
GOMEET_SMOKE_PUBLIC_URL=https://meet.example.com scripts/docker-smoke.sh
```
