# Browser Smoke

GoMeet does not carry Playwright, Selenium, Cypress, or another browser automation dependency. The optional browser smoke runner uses only Node's standard library plus an installed Chrome/Chromium binary through the Chrome DevTools Protocol.

Run the automated browser smoke when Chrome is available:

```bash
node scripts/browser-smoke.mjs
```

Useful overrides:

```bash
CHROME_BIN=/usr/bin/google-chrome-stable node scripts/browser-smoke.mjs
GOMEET_BROWSER_SMOKE_PORT=18080 GOMEET_BROWSER_SMOKE_CHROME_PORT=19222 node scripts/browser-smoke.mjs
```

The runner starts `go run ./cmd/gomeet` with a disposable SQLite database, creates the first admin in the browser, creates and edits a workspace event through the workspace UI, opens the public booking page, verifies local assets/no CDN, drives month/week navigation, checks field preservation across calendar swaps, selects a slot, submits a free booking, and confirms the booked slot is no longer offered. It also creates a paid event, submits a paid booking, saves a payment reference from the public manage page, confirms payment from the authenticated workspace booking detail page, verifies the paid/confirmed UI state on public and workspace pages, confirms the paid slot remains hidden, and opens the admin users/workspaces page.

The child app receives normal system variables such as `PATH` and preserves `CHROME_BIN` for the browser process, but it does not inherit arbitrary `GOMEET_*` values from the operator shell. The runner explicitly uses the development environment, local HTTP, insecure local cookies, a disabled email worker with empty SMTP settings, and disabled automatic calendar sync.

If Chrome is unavailable in an environment, use the manual checkpoints below before a release when htmx/Alpine behavior changes or when validating browser behavior after packaging changes.

Start a local server with representative data, then open the public booking page and an authenticated workspace in a real browser.

## Asset Loading

- Open DevTools Network and reload `/pages/default/events/<event-slug>?view=month&date=<YYYY-MM-DD>`.
- Confirm these exact local asset elements exist in the DOM: `link[href="/ui/assets/style.css"]`, `script[src="/ui/assets/htmx.min.js"]`, `script[src="/ui/assets/alpine.min.js"]`, and `script[src="/ui/assets/workspace.js"]`.
- Confirm `window.htmx` and `window.Alpine` are present after the page loads.
- Confirm there are no requests to CDN hosts such as `unpkg.com`, `cdn.jsdelivr.net`, `htmx.org`, or `alpinejs.dev`.
- Confirm the booking and workspace pages render usable content before JavaScript finishes loading.

## Public Booking htmx And Alpine

- Open a public page event, for example `/pages/acme/events/intro-call?view=month&date=2026-07-13`.
- Confirm `#booking-calendar` contains `form.booking-flow[data-booking-flow]` and a `.booking-calendar-region`.
- Click `Next month` and `Previous month`; confirm only `#booking-calendar` changes and a marker set on `window` before the click still exists afterward.
- Click `Week`, then `Next week` and `Previous week`; confirm the DOM contains `.week-grid[aria-label="Available week"]` and at least one `input[name="start_at"]` when availability exists.
- Change the browser timezone to one that differs from the event timezone; confirm `[data-booking-timezone]`, visible slot hours, and the selected date/time use the browser timezone after initial load and calendar navigation. Confirm the event-date timezone note is visible.
- Select a slot with `input[name="start_at"]`; confirm `[data-confirmation-step]` is visible, `[data-selected-date]` is not `-`, and `[data-selected-time]` is not `-`.
- Fill `input[name="customer_name"]`, `input[name="customer_email"]`, `input[name="customer_phone"]`, `textarea[name="customer_notes"]`, and at least one `input[name="guest_email"]` after pressing `[data-add-guest]`.
- Navigate between Month and Week using the page controls; confirm those field values are still populated after the htmx/fetch calendar swap.
- Submit the form; confirm the browser lands on `/bookings/<uid>/success?token=<token>` and the page contains `You're booked` or `Your time is held`.
- Return to `/pages/<page>/events/<event>?view=week&date=<YYYY-MM-DD>`; confirm the submitted `start_at` value no longer appears as an available `input[name="start_at"]`.
- For a paid event, confirm the public page shows `Payment required`, submit a booking, confirm the success page says `Your time is held`, shows `Payment status: pending`, and includes the configured payment instructions.
- Open `Manage booking` from the paid success page, save a payment reference, and confirm the manage page keeps the reference while still showing `Status: pending / payment: pending`.
- Open the authenticated workspace weekly meetings view for the paid booking date; confirm the pending paid hold appears with `payment: pending` and the saved payment reference.
- Open the workspace booking detail page, click `Confirm payment`, and confirm the detail page shows `confirmed` status and `paid` payment state.
- Reopen the paid public success/manage pages; confirm they show `Your booking is confirmed`, `Payment status: paid`, and `Status: confirmed / payment: paid`.

## No-JS Fallback

- Disable JavaScript in the browser or use a no-JS profile.
- Reload the same public booking URL.
- Use Month and Week links; confirm full-page navigation still works through normal links.
- Select an available slot and submit the booking form; confirm server-rendered validation errors or success are visible without htmx/Alpine.

## Workspace htmx And Alpine

- Sign in and open a workspace page, for example `/app/pages/acme/workspace`.
- Confirm the warm workspace masthead shows the workspace name as the `h1`, readiness as a secondary badge, one primary `Create event` action, an `Admin` disclosure for global controls, and section links for meetings, events, availability, and calendar sync.
- If multiple workspaces are accessible, open `[data-workspace-switcher]`, switch workspaces, and confirm the selected workspace remains the return target after opening `Users & workspaces` or `System status`. With one workspace, confirm the workspace identity is static instead of an empty disclosure.
- Confirm the workspace page contains `.events[aria-label="Event links"]`, `.preview-panel[aria-label="Availability preview"]`, `.scheduled-panel[aria-label="Scheduled meetings"]`, and `.calendar-sync-panel[aria-label="Calendar sync"]`.
- Open `/app/pages/<page>/workspace/events/new`; confirm `form.event-config-form` exists, fill name/description, and submit.
- Confirm the browser returns to `/app/pages/<page>/workspace` and the new event card includes the event name, public booking URL field, `Open booking page`, and `Edit`.
- Open `/app/pages/<page>/workspace/events/<event>/edit`; confirm the three-step editor and interactive weekly availability calendar render, change a value, submit, and confirm the workspace card shows the edited value.
- Confirm htmx workspace preview/navigation updates target regions without a full-page reload by changing the preview date and checking `#availability-preview` changes while the page shell remains in place.
- Use an Alpine-enhanced control such as copy feedback or paid-event field toggles; confirm the control state updates and the underlying form values remain correct.
- In Calendar sync, confirm the copy explains automatic background sync, enabled sources expose `Sync now`, and source diagnostics show last successful and failed synchronization separately.

## Admin Users Page

- Sign in as an admin and open `/admin/users`.
- Confirm the page shows the People directory, explicit `Global administrator` state, workspace access tags, and the internal system identity is not visible.
- Create a login user, grant and remove global access, assign and remove workspace access, and remove the user. Confirm self-removal and self-demotion are unavailable.
- Confirm an existing workspace identity without credentials appears as `Login unavailable` and exposes `Enable login`.
- Confirm each workspace card contains its own rename, assigned-user labels, add-access control, and access-removal confirmation.
