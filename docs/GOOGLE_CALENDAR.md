# Google Calendar

GoMeet works with Google Calendar in two independent directions. Use both for a complete setup. For other calendars, see `docs/CALDAV_AND_INVITES.md`.

| Direction | What it does | How |
| --- | --- | --- |
| Google → GoMeet (busy time) | Your existing Google events block public booking slots. | Secret iCal address, see `docs/OPERATOR_GUIDE.md`. No Google Cloud setup. |
| GoMeet → Google (write bookings) | Confirmed bookings appear in your Google Calendar; cancellations and reschedules update it. | Google OAuth, this document. |

## How write-back behaves

- Each host connects their own Google account from the workspace **Calendars** panel. Bookings for events that host owns are written to that account's **primary** calendar.
- Only confirmed bookings are written. Pending paid holds are not. Cancelled, expired, and rescheduled bookings are removed or moved.
- A background worker runs every minute. Google failures never block or change a booking; each failed write is retried with backoff (1 minute, doubling, at most hourly) and the latest error is shown in the Calendars panel.
- Invitees are **not** added as Google guests, so Google never sends its own invitations next to GoMeet's emails. The invitee's name, email, phone, and notes are in the event description.
- Event IDs are derived from the booking, so retries never create duplicates. When the same Google calendar is also imported through its iCal address, GoMeet ignores its own events so a cancelled slot frees up immediately.
- GoMeet asks only for the `calendar.events` scope (plus `openid email` to display which account is connected). It cannot read calendar settings or sharing.
- Disconnecting revokes the grant at Google. Events that were already written stay in Google Calendar.

## One-time Google Cloud setup

1. Open <https://console.cloud.google.com/>, create a project (for example `GoMeet`), and select it.
2. **APIs & Services → Library**: enable **Google Calendar API**.
3. **APIs & Services → OAuth consent screen** (Google Auth Platform):
   - User type: **External** for a personal Gmail account, or **Internal** for a Google Workspace domain.
   - App name `GoMeet`, your support and developer email.
   - Data access / scopes: add `.../auth/calendar.events`, `openid`, and `email`.
   - For **External**: add your Google address under **Test users**, then **Publish app** (status *In production*). Unverified apps show a "Google hasn't verified this app" warning you can continue past; that is expected for a private tool.
4. **APIs & Services → Credentials → Create credentials → OAuth client ID**:
   - Application type: **Web application**.
   - Authorized redirect URI: `<GOMEET_PUBLIC_URL>/app/google/callback`, for example `https://meet.example.com/app/google/callback`. It must match `GOMEET_PUBLIC_URL` exactly.
5. Copy the client ID and secret into `GOMEET_GOOGLE_CLIENT_ID` and `GOMEET_GOOGLE_CLIENT_SECRET` (the k3s Secret or `.env`) and restart GoMeet. **System status** shows *Google Calendar: Configured*.

Important: while an External app stays in **Testing** status, Google expires its refresh tokens after 7 days and write-back stops with "Reconnect Google Calendar". Publishing the app (step 3) avoids that. Internal Workspace apps are not affected.

## Connect and verify

1. Sign in to GoMeet as the host, open the workspace, and scroll to **Calendars**.
2. Click **Connect Google Calendar**, choose your account, and allow access.
3. Book a test slot on the public page. Within about a minute the event appears in Google Calendar and the panel shows a **Last write** time.
4. Cancel the test booking from the workspace and confirm the event disappears.

If the panel shows an error, it describes the last failure. "Reconnect Google Calendar" means the grant was revoked or expired: click **Disconnect**, then **Connect Google Calendar** again.

## Security notes

- The OAuth refresh token is stored in SQLite (`google_calendar_connections`), like iCal source URLs. Protect the database and its backups. If a backup leaks, disconnect in GoMeet and remove GoMeet under <https://myaccount.google.com/permissions>.
- The OAuth `state` is bound to a short-lived, HTTP-only cookie and checked in constant time on callback. Connect and disconnect require a signed-in GoMeet user; disconnect is a same-origin POST.
