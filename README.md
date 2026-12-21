# GoMeet

[![CI](https://github.com/wojtekw92/gomeet/actions/workflows/ci.yml/badge.svg)](https://github.com/wojtekw92/gomeet/actions/workflows/ci.yml)

**Self-hosted scheduling for individuals and small teams.** Share a booking link, let guests choose a time in their own time zone, and keep your bookings in a SQLite database on your server.

[Try it locally](#try-it-locally) · [Deploy with Docker Compose](docs/PRODUCTION.md#single-server-quick-start) · [Operator guide](docs/OPERATOR_GUIDE.md)

![GoMeet booking page for a 30-minute intro call, showing a monthly calendar and available times in the guest’s time zone](docs/booking.png)

## How it works

1. **Set your hours.** Create an event type, choose its duration, and leave buffers between appointments. Import busy time from your calendar to block conflicts.
2. **Share one link.** Guests choose a day and time, answer your questions, and book without creating an account.
3. **Manage changes by email.** Guests get a private link to reschedule or cancel. You can have confirmed bookings added to your calendar automatically.

GoMeet runs as one Go process. It serves the UI, syncs calendars, and retries email delivery in the background. The browser assets ship with the binary, so there’s no frontend build or CDN dependency.

## Try it locally

You’ll need [Go](https://go.dev/dl/) 1.25.12 or newer and a C compiler for SQLite.

```bash
git clone https://github.com/wojtekw92/gomeet.git
cd gomeet
GOMEET_ADDR=127.0.0.1:8080 go run ./cmd/gomeet
```

Open [localhost:8080/setup](http://localhost:8080/setup) to create the first admin. Create a 30-minute event, copy its public link, and open it in a private browser window to try booking as a guest.

Local data goes into `gomeet.db`. In development, GoMeet skips email delivery unless you configure SMTP.

## Connect your calendar

Reading busy time and writing bookings are separate settings. For two-way scheduling, enable busy-time import and choose **one** way to add bookings.

| Goal | Setup |
| --- | --- |
| Hide times when you’re already busy | Add a private iCal feed in [Calendar sync](docs/OPERATOR_GUIDE.md) |
| Add bookings to Google Calendar | [Connect Google with OAuth](docs/GOOGLE_CALENDAR.md) |
| Add bookings to iCloud, Fastmail, or Nextcloud | [Connect CalDAV](docs/CALDAV_AND_INVITES.md) |
| Receive calendar invitations by email | [Enable email invites](docs/CALDAV_AND_INVITES.md) |

Busy-time imports run every 15 minutes by default. When switching from another scheduler, check that existing appointments block the right slots before sharing your new link.

## Deploy on one server

The [single-server guide](docs/PRODUCTION.md#single-server-quick-start) uses Docker Compose, Caddy for HTTPS, and a persistent SQLite volume. Bring a domain and an SMTP account with STARTTLS. Production uses the CLI to create the first admin.

Run one GoMeet instance per database. Check `/readyz` for readiness and `/admin/status` for email and calendar sync issues. Schedule [SQLite backups](docs/PRODUCTION.md#sqlite-backup-and-restore) and keep a copy off the server.

**Beta scope:** GoMeet supports free bookings and paid appointments with manual payment confirmation. It doesn’t process card payments or automatically route guests between teammates.

## Development

```bash
go test ./...                              # Go packages and HTTP end-to-end tests
node scripts/browser-smoke.mjs             # Node.js and Chrome; includes responsive layouts
GOMEET_ENV=development scripts/docker-smoke.sh --backup-restore
```

[Configuration and API examples](docs/REFERENCE.md) · [Browser testing](docs/BROWSER_SMOKE.md) · [Architecture](CONTEXT.md) · [Release guide](docs/RELEASE.md)
