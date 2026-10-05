# Beta Operator Guide

This guide is for day-to-day beta operation. It is separate from the longer production runbook and is not product-facing copy.

## First Admin

Create the first admin before sharing any booking links. For production, do this from the CLI before enabling reverse-proxy or DNS exposure because `/setup` is disabled:

1. Generate a unique strong password with a password manager and run `gomeet bootstrap-admin -email admin@example.com -name Admin -password '<generated-strong-password>'` from the deployed environment. Do not use the placeholder literally.
2. In development only, you may instead open `/setup` in the browser and create the admin account.
3. After one admin exists, `/setup` is disabled. Sign in at `/login`.

To reset an existing admin password, generate a new unique password and run `gomeet reset-password -email EMAIL -password PASSWORD` from a trusted operator shell. Command-line arguments may be recorded in shell history or visible to local processes.

## Beta Go/No-Go

Go only after these checks pass for the target deployment:

- Public booking and manage links use the configured HTTPS `GOMEET_PUBLIC_URL`.
- `GOMEET_SECURE_COOKIES=true` when users access the service over HTTPS.
- SMTP is configured and one test confirmation email arrives.
- Backup and restore have been tested for the target deployment path.
- One free booking rehearsal is complete from signed-out booking through workspace verification.
- If paid events are used, one paid rehearsal is complete through reference submission and authenticated workspace confirmation.
- If calendar sync is used, one sync rehearsal is complete and imported busy time affects availability.
- Support/contact ownership is confirmed before links go to beta users.
- Workspace members can access their assigned workspaces and use current workspace tools there. Member, admin, and owner roles are access labels for now, not granular permissions.

## Create An Event

Use the workspace UI rather than public pages:

1. Sign in and open `/app/pages/default/workspace`, or the target page workspace.
2. Create or edit the event from the event controls.
3. Set name, timezone, duration, slot interval, notice window, future booking window, availability, and exceptions. The public booking window must be greater than zero and cannot exceed 365 days.
4. For paid events, enable paid booking, set price, currency, payment instructions, and payment hold TTL.
5. Use the availability preview before sharing the link.

## Share A Booking Link

From the workspace event card, copy the public booking URL and test it in a signed-out or private browser.

Before sending it to beta users, confirm:

- The public URL uses the configured HTTPS domain.
- The event name, timezone, availability, and instructions are correct.
- SMTP is configured, then verified by one arriving test confirmation email.
- The manage link in the email opens the public HTTPS site.

## Handle A Free Booking

Free bookings are confirmed when the invitee completes the public booking form.

Operator checks:

- Open the workspace scheduled meetings list.
- Confirm the meeting appears with status `confirmed` and payment `none`.
- If needed, open the booking detail page to review customer notes, guests, or cancel the booking.
- Use `/admin/status` if the invitee or host email did not arrive.

## Handle A Manual Paid Booking

Paid bookings use the manual provider only. GoMeet does not verify external payment settlement.

1. Invitee books the slot and receives payment instructions.
2. Booking starts as `pending` with `payment_status=pending`; the held slot blocks availability until confirmation, cancellation, or expiry.
3. Invitee opens their manage page and saves a payment reference or note.
4. Operator verifies the payment outside GoMeet using the submitted reference.
5. Operator opens the booking detail page from the workspace scheduled meetings list.
6. If the hold has not expired and payment is verified, click `Confirm payment`.
7. Booking becomes confirmed/paid and confirmation emails are queued for delivery.

Important expiry behavior:

- The host cannot confirm payment after the hold expires.
- Expired paid holds become `expired` and release the slot.
- The expiry worker normally runs every `GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL`, default `1m`.
- Relevant pages also expire stale pending holds opportunistically when opened.

Use the booking detail payment history to audit reference submissions and confirmation attempts.

## Sync Calendar

Enabled calendar sources sync automatically every `GOMEET_CALENDAR_SYNC_INTERVAL`, default `15m`.

1. Open the workspace calendar sync panel.
2. Add a named private iCal URL, for example `work`.
3. Enable the source and save it.
4. Click `Sync now` to verify a new source immediately.
5. Check source status, last sync, last successful sync, last failed sync, and imported busy windows.

The background worker syncs once during startup and then on the configured interval. Automatic and manual sync import conflicts one year ahead, matching the maximum public booking window. Manual Sync now remains available for troubleshooting.

### Google Calendar

Google Calendar works through a private iCal feed without OAuth:

1. In Google Calendar, open **Settings**, select the calendar under **Settings for my calendars**, and open **Integrate calendar**.
2. Copy **Secret address in iCal format**.
3. In GoMeet, add it as a named calendar source, enable it, and click **Sync now**.
4. Confirm a known Google event blocks the matching public GoMeet slot.
5. Leave the source enabled and later confirm its last successful sync advances automatically.

The iCal connection is read-only. To also add bookings to your calendar, use the workspace Calendars panel: Google (`docs/GOOGLE_CALENDAR.md`), CalDAV, or email invites (`docs/CALDAV_AND_INVITES.md`). Some Google Workspace administrators disable secret iCal addresses; those accounts require an administrator policy change or a future Google OAuth integration.

Treat the secret address like a password. GoMeet stores the source URL and imported event UID, summary, start, and end values in SQLite and its backups. If the address or a backup is exposed, reset the private address in Google Calendar and replace it in GoMeet.

## Check Failed Emails And Status

Use `/admin/status` after signing in.

Check these areas during beta support:

- DB and migration readiness.
- Unsafe production configuration warnings.
- Email queue counts and oldest pending, retryable, or in-progress rows.
- Stale in-progress email rows.
- Last sent and failed email delivery by kind and recipient.
- Paid hold status and expiry worker freshness.
- Calendar sources that failed, never synced successfully, or are stale.

If email delivery fails, compare `/admin/status` with SMTP provider logs. Email delivery is at-least-once, so duplicate emails are possible after retry or crash recovery.

## Backup And Restore

The database path is `GOMEET_DB_PATH`. With SQLite WAL mode, live state may be split across `gomeet.db`, `gomeet.db-wal`, and `gomeet.db-shm`.

Safe backup options:

- Stop GoMeet and copy all three files together when sidecar files exist.
- While GoMeet is running, prefer SQLite online backup, for example `sqlite3 /var/lib/gomeet/gomeet.db ".backup /backup/gomeet-$(date +%F-%H%M%S).db"`.
- For Docker Compose, use the backup and restore commands in `docs/PRODUCTION.md`.

Restore basics:

1. Stop GoMeet.
2. Restore the backup database file.
3. If restoring an online `.backup` output, remove old `gomeet.db-wal` and `gomeet.db-shm` sidecars.
4. Start GoMeet.
5. Check `/healthz`, `/readyz`, `/admin/status`, and a known booking or event.

Do not copy only `gomeet.db` from a running service; recent transactions can be in the WAL file.

## Personal Data Retention And Deletion

GoMeet does not automatically delete beta personal data. Collect only what is needed, tell beta users the retention period, and periodically remove data that is no longer required through a tested operator-controlled process. Handle deletion requests manually and expire affected backups on the documented backup-retention schedule.

## Known Limitations

- Payments are manual only; GoMeet does not verify settlement automatically.
- Calendar sync uses periodic iCal polling rather than provider push notifications or OAuth webhooks.
- Calendar sync supports a bounded iCal recurrence subset; unsupported RRULE parts fail sync with a clear error.
- Email delivery is at-least-once, not exactly-once; retries can produce duplicates.
- Booking manage, cancel, reschedule, and guest decline URLs are bearer-token links. Anyone with the link can use that action.
- Public and admin routes have bounded in-process fixed-window limits. Configure `GOMEET_TRUSTED_PROXY_CIDRS` for the immediate proxy so clients are separated safely; keep authoritative rate limits at the HTTPS edge alongside WAF or bot protection. Public booking creation is limited to 5 attempts per client/event/hour.
- There is no full browser automation suite; use the smoke docs and manual checks before sharing beta links.
