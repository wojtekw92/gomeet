# CalDAV Calendars And Email Invites

GoMeet can put confirmed bookings into your calendar in three ways. Pick one per host; using more than one shows each booking twice.

| Option | Works with | Setup |
| --- | --- | --- |
| Google Calendar | Google accounts | Google OAuth, see `docs/GOOGLE_CALENDAR.md` |
| CalDAV | Apple iCloud, Fastmail, Nextcloud, Zoho, mailbox.org, Synology, Radicale, and other CalDAV servers | Server URL, username, app password |
| Email invites | Any calendar that reads invites from email: Outlook / Microsoft 365, Apple Mail, Thunderbird, Gmail | One checkbox |

All three live in the workspace **Calendars** panel under **Add bookings to your calendar**. Settings are per signed-in host and apply to bookings of the events that host owns.

Busy-time blocking is separate and works with any provider through a private iCal link (**Calendar sync**, same panel).

## CalDAV

### Connect

1. Create an **app-specific password** at your provider. Never use your main password.
   - iCloud: <https://appleid.apple.com> → Sign-In and Security → App-Specific Passwords.
   - Fastmail: Settings → Privacy & Security → App passwords (access: Calendars).
   - Nextcloud: Settings → Security → Devices & sessions → Create new app password.
2. In GoMeet, open **Calendars → iCloud, Fastmail, Nextcloud (CalDAV) → Connect CalDAV calendar** and enter:

   | Provider | Server URL | Username |
   | --- | --- | --- |
   | iCloud | `https://caldav.icloud.com` | Apple ID email |
   | Fastmail | `https://caldav.fastmail.com` | Fastmail email |
   | Nextcloud | `https://your-server/remote.php/dav` | Nextcloud user |
   | Other | The server's CalDAV URL, or a direct calendar collection URL | Account user |

3. Optionally type a **Calendar name** (for example `Work`). Leave it empty to use the account's first event calendar. If the name does not exist, GoMeet lists the calendars it found.
4. **Connect calendar**. GoMeet discovers the calendar and checks the credentials before saving anything.

### Behaviour

- A background worker runs every minute. Confirmed bookings are stored as `<event-id>.ics` in the chosen calendar; cancellations, expiries, and reschedules delete or update them.
- Events carry no organizer or attendees, so the CalDAV server never emails your invitee.
- Failed writes are retried with backoff (1 minute, doubling, at most hourly). The latest error is shown in the panel; a credential error reads "rejected the username or app password".
- **Disconnect** removes the stored credentials. Events already written stay in the calendar.
- If the same calendar is also imported for busy time, GoMeet ignores its own events, so a cancelled slot frees up immediately.

### Security

- The app password is stored in SQLite (`caldav_connections`), like iCal source URLs and Google refresh tokens. Protect the database and backups; if one leaks, revoke the app password at the provider.
- CalDAV requests follow the same rules as iCal fetching: HTTPS only, and hosts that resolve to private, loopback, or link-local addresses are rejected, including after redirects. A Nextcloud reachable only on a private network cannot be connected.

## Email invites

Tick **Attach calendar invites to my booking emails** and **Save**. From then on, the host notification emails include a `booking.ics` invite:

- New, paid, and rescheduled bookings send `METHOD:REQUEST`; your mail app adds or moves the event.
- Cancellations send `METHOD:CANCEL`; your mail app removes it.
- Pending paid holds and payment references do not carry an invite, because they are not on the calendar yet.

The invite describes the same meeting as the invitee's invite (same UID, you as organizer, the invitee as attendee), so calendar apps keep one event per booking. It requires working SMTP; check **System status** for email delivery.
