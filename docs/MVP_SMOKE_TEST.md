# MVP Smoke/E2E Checklist

Legacy note: this checklist is retained as historical MVP coverage and is not the current release-candidate gate. For current operator and release validation, use `docs/RELEASE.md`, `docs/BROWSER_SMOKE.md`, and `docs/OPERATOR_GUIDE.md`.

Repeatable local smoke test for the MVP. It avoids browser automation and new dependencies; use a browser for UI flows and `curl`/SQLite CLI commands where checks are faster.

## Setup

Use a disposable database:

```bash
export GOMEET_ADDR=:8080
export GOMEET_DB_PATH=/tmp/gomeet-smoke.db
export GOMEET_PUBLIC_URL=http://localhost:8080
rm -f /tmp/gomeet-smoke.db /tmp/gomeet-smoke.db-wal /tmp/gomeet-smoke.db-shm cookies.txt
go run ./cmd/gomeet bootstrap-admin -email admin@example.com -name Admin -password 'change-me'
go run ./cmd/gomeet
```

In another terminal:

```bash
curl -i http://localhost:8080/healthz
```

Expected: `200 OK` and body `ok`.

In the command terminal, use future dates. These examples assume Monday `2026-07-13`:

```bash
export SMOKE_DAY=2026-07-13
export SMOKE_START_FREE=2026-07-13T09:00:00+02:00
export SMOKE_START_FREE_2=2026-07-13T09:30:00+02:00
export SMOKE_START_PAID=2026-07-13T10:00:00+02:00
export SMOKE_START_EXPIRED=2026-07-13T10:30:00+02:00
export SMOKE_START_RESCHEDULE=2026-07-13T10:30:00+02:00
```

## Login

Browser flow:

- Open `http://localhost:8080/login`.
- Sign in with `admin@example.com` / `change-me`.
- Confirm redirect to `http://localhost:8080/app/pages/default/workspace`.

Cookie flow for API commands:

```bash
curl -i -c cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -d 'email=admin@example.com&password=change-me' \
  http://localhost:8080/login
```

Expected: `303 See Other`, `Set-Cookie: gomeet_session=...`, and `Location: /app/pages/default/workspace`.

## Event Creation

Create a free event:

```bash
curl -i -X PUT http://localhost:8080/admin/pages/default/events/free-smoke \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "host_user_uid": "admin",
      "name": "Free Smoke",
      "description": "Free MVP smoke test booking link",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "availability": [{"weekday": "Monday", "start": "09:00", "end": "11:00"}],
      "exceptions": []
    }
  }'
```

Create a paid manual event:

```bash
curl -i -X PUT http://localhost:8080/admin/pages/default/events/paid-smoke \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "host_user_uid": "admin",
      "name": "Paid Smoke",
      "description": "Paid MVP smoke test booking link",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "paid": true,
      "price_cents": 5000,
      "currency": "PLN",
      "payment_ttl_minutes": 15,
      "payment_instructions": "Manual smoke payment: mark paid from workspace after confirming transfer.",
      "availability": [{"weekday": "Monday", "start": "09:00", "end": "11:00"}],
      "exceptions": []
    }
  }'
```

Expected for both: `200 OK` with returned `event.slug` matching the path.

Browser check:

- Open `http://localhost:8080/app/pages/default/workspace`.
- Confirm both event cards exist and their public URLs point to `/pages/default/events/free-smoke` and `/pages/default/events/paid-smoke`.
- Open `http://localhost:8080/pages/default/events/free-smoke?date=$SMOKE_DAY` and confirm available slots render.

## Public Free Booking

```bash
curl -i -X POST http://localhost:8080/pages/default/events/free-smoke/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "'"$SMOKE_START_FREE"'",
    "customer_name": "Ada Free",
    "customer_email": "ada-free@example.com",
    "customer_phone": "+48123123123",
    "customer_notes": "Free smoke booking",
    "guest_emails": ["guest-free@example.com"]
  }' | tee /tmp/gomeet-free-booking.json
```

Expected: `201 Created`, `status=confirmed`, `payment_status=none`, a `manage_url`, and one guest with `status=invited`.

Browser check:

- Open `http://localhost:8080/pages/default/events/free-smoke?date=$SMOKE_DAY`.
- Confirm the booked slot is no longer available.
- Open the `manage_url` from the response and confirm the manage page shows the booking details.

## Paid Manual Booking

```bash
curl -i -X POST http://localhost:8080/pages/default/events/paid-smoke/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "'"$SMOKE_START_PAID"'",
    "customer_name": "Pat Paid",
    "customer_email": "pat-paid@example.com",
    "customer_phone": "+48123123124",
    "customer_notes": "Paid smoke booking"
  }' | tee /tmp/gomeet-paid-booking.json
```

Expected: `201 Created`, `status=pending`, `payment_status=pending`, non-empty `expires_at`, non-empty `manage_url`, and manual payment instructions on the success/manage page.

## Admin Confirm Payment

Find the pending paid booking:

```bash
curl -s 'http://localhost:8080/admin/bookings?start=2026-07-13T00:00:00Z&end=2026-07-14T00:00:00Z' \
  -b cookies.txt | tee /tmp/gomeet-admin-bookings.json
```

Copy the paid booking `payment_provider_id`, then confirm it:

```bash
export PROVIDER_ID=<payment_provider_id>
curl -i -X POST "http://localhost:8080/payments/manual/$PROVIDER_ID/confirm" \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080'
```

Expected: `200 OK`, `status=confirmed`, `payment_status=paid`, and non-empty `paid_at`.

Workspace UI check:

- Open `http://localhost:8080/app/pages/default/workspace`.
- Open the paid booking detail.
- Confirm payment state is paid/confirmed and the confirm button is gone or no longer applicable.

## Expired Hold

Create a paid event with a short TTL:

```bash
curl -i -X PUT http://localhost:8080/admin/pages/default/events/expired-smoke \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "host_user_uid": "admin",
      "name": "Expired Smoke",
      "description": "Expired hold smoke test",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "paid": true,
      "price_cents": 5000,
      "currency": "PLN",
      "payment_ttl_minutes": 1,
      "payment_instructions": "Do not pay; smoke test hold expiry.",
      "availability": [{"weekday": "Monday", "start": "09:00", "end": "11:00"}],
      "exceptions": []
    }
  }'

curl -i -X POST http://localhost:8080/pages/default/events/expired-smoke/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "'"$SMOKE_START_EXPIRED"'",
    "customer_name": "Eli Expired",
    "customer_email": "eli-expired@example.com"
  }'
```

Wait at least 70 seconds, then touch a path that expires pending holds:

```bash
curl -s 'http://localhost:8080/admin/bookings?start=2026-07-13T00:00:00Z&end=2026-07-14T00:00:00Z' \
  -b cookies.txt | tee /tmp/gomeet-expired-bookings.json
```

Expected: the expired test booking changes to `status=expired` and is no longer confirmable. The held slot is available again on `http://localhost:8080/pages/default/events/expired-smoke?date=$SMOKE_DAY`.

## Manage And Reschedule

Use the free booking `manage_url` from `/tmp/gomeet-free-booking.json`.

Browser flow:

- Open the `manage_url`.
- Click the reschedule action.
- Choose `$SMOKE_START_RESCHEDULE` if available.
- Confirm the page shows a rescheduled success state.
- Open `http://localhost:8080/pages/default/events/free-smoke?date=$SMOKE_DAY` and confirm the old slot is released and the new slot is blocked.

Form POST equivalent:

```bash
export BOOKING_UID=<uid_from_manage_url>
export MANAGE_TOKEN=<token_from_manage_url>
curl -i -X POST "http://localhost:8080/bookings/$BOOKING_UID/reschedule?token=$MANAGE_TOKEN" \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --data-urlencode "start_at=$SMOKE_START_RESCHEDULE"
```

Expected: `303 See Other` to `/bookings/{uid}/reschedule?token=...&rescheduled=1`.

## Cancellation And Rebooking

Cancel through the public manage link:

```bash
curl -i -X POST "http://localhost:8080/bookings/$BOOKING_UID/cancel?token=$MANAGE_TOKEN" \
  -H 'Content-Type: application/x-www-form-urlencoded'
```

Expected: `303 See Other` to `/bookings/{uid}/cancel?token=...&cancelled=1`.

Rebook the released slot:

```bash
curl -i -X POST http://localhost:8080/pages/default/events/free-smoke/bookings \
  -H 'Content-Type: application/json' \
  -d '{
    "start_at": "'"$SMOKE_START_FREE_2"'",
    "customer_name": "Rae Rebook",
    "customer_email": "rae-rebook@example.com"
  }'
```

Expected: `201 Created`; cancelled bookings do not block future bookings.

Admin cancellation equivalent:

```bash
curl -i -X POST "http://localhost:8080/admin/bookings/$BOOKING_UID/cancel" \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080'
```

Expected: `204 No Content` for an active booking.

## Guest Decline

The JSON booking response includes guest `uid` but not the private decline token. In a local smoke run, inspect the disposable SQLite database to retrieve it:

```bash
sqlite3 /tmp/gomeet-smoke.db \
  "select bookings.uid as booking_uid, booking_guests.uid as guest_uid, booking_guests.decline_token, booking_guests.email, booking_guests.status from booking_guests join bookings on bookings.id = booking_guests.booking_id;"
```

Decline the guest invitation:

```bash
export GUEST_BOOKING_UID=<booking_uid>
export GUEST_UID=<guest_uid>
export GUEST_TOKEN=<decline_token>
curl -i "http://localhost:8080/bookings/$GUEST_BOOKING_UID/guests/$GUEST_UID/decline?token=$GUEST_TOKEN"
curl -i -X POST "http://localhost:8080/bookings/$GUEST_BOOKING_UID/guests/$GUEST_UID/decline?token=$GUEST_TOKEN"
```

Expected: GET shows a confirmation page; POST shows `You have declined this invitation`. Admin booking list shows that guest `status=declined`. The booking itself remains active unless separately cancelled.

## Calendar Sync Success And Failure

Save and sync inline iCal data through the admin API:

```bash
curl -i -X PUT http://localhost:8080/admin/users/admin/calendars/work \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{"url":"https://calendar.example.com/work.ics","enabled":true}'

curl -i -X POST http://localhost:8080/admin/users/admin/calendars/sync \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "source_name":"work",
    "from":"2026-07-13T00:00:00Z",
    "until":"2026-07-14T00:00:00Z",
    "ical":"BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:busy-smoke-1\nDTSTART:20260713T070000Z\nDTEND:20260713T073000Z\nSUMMARY:Busy\nEND:VEVENT\nEND:VCALENDAR"
  }'
```

Expected: `200 OK`, `busy_windows=1`. The corresponding 09:00 Europe/Warsaw slot should be unavailable for events using host `admin`.

Failure checks:

```bash
curl -i -X PUT http://localhost:8080/admin/users/admin/calendars/private \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{"url":"http://127.0.0.1/calendar.ics","enabled":true}'

curl -i -X POST http://localhost:8080/admin/users/admin/calendars/sync \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "source_name":"work",
    "from":"2026-07-13T00:00:00Z",
    "until":"2026-07-14T00:00:00Z",
    "ical":"not an ical file"
  }'
```

Expected: private/localhost URL save or fetch is rejected; invalid iCal sync returns `400` with an error envelope.

Workspace UI check:

- Open `http://localhost:8080/app/pages/default/workspace`.
- In Calendar sync, save an invalid URL such as `http://127.0.0.1/calendar.ics` and confirm a friendly error is shown.
- Save and enable a valid HTTPS iCal URL, click `Sync now`, and confirm imported busy windows block matching public slots.
- Wait for `GOMEET_CALENDAR_SYNC_INTERVAL` or temporarily use a short interval, then confirm the last successful sync advances without another manual action.
- Restart GoMeet and confirm the calendar worker records its startup run in `/admin/status`.

## CSRF And Reverse Proxy Sanity

Same-origin requests should pass:

```bash
curl -i -X PUT http://localhost:8080/admin/pages/default/events/csrf-smoke \
  -b cookies.txt \
  -H 'Origin: http://localhost:8080' \
  -H 'Content-Type: application/json' \
  -d '{
    "event": {
      "host_user_uid": "admin",
      "name": "CSRF Smoke",
      "timezone": "Europe/Warsaw",
      "duration_minutes": 30,
      "slot_interval_minutes": 30,
      "buffer_before_minutes": 0,
      "buffer_after_minutes": 0,
      "min_notice_minutes": 0,
      "max_future_minutes": 43200,
      "availability": [{"weekday":"Monday","start":"09:00","end":"10:00"}],
      "exceptions": []
    }
  }'
```

Cross-origin or missing-origin state changes should fail:

```bash
curl -i -X PUT http://localhost:8080/admin/pages/default/events/csrf-smoke \
  -b cookies.txt \
  -H 'Origin: http://evil.example' \
  -H 'Content-Type: application/json' \
  -d '{"event":{"name":"Blocked"}}'

curl -i -X PUT http://localhost:8080/admin/pages/default/events/csrf-smoke \
  -b cookies.txt \
  -H 'Content-Type: application/json' \
  -d '{"event":{"name":"Blocked"}}'
```

Expected: both fail with `403 Forbidden`.

Reverse proxy sanity for production/staging:

- Set `GOMEET_PUBLIC_URL=https://meet.example.com` to the external HTTPS origin.
- Set `GOMEET_SECURE_COOKIES=true` when traffic reaches users through HTTPS.
- Confirm login response sets `Secure; HttpOnly; SameSite=Lax` on `gomeet_session`.
- Confirm reverse proxy forwards `Host` as the public host, because CSRF checks compare `Origin`/`Referer` to the request scheme and host or to `GOMEET_PUBLIC_URL`.
- Confirm a POST with `Origin: https://meet.example.com` succeeds through the proxy and a POST with another origin returns `403`.
- Confirm generated email/manage links use the public HTTPS base URL.

## SQLite Backup And Restore Drill

Stop the app before this simple file-copy drill, or use SQLite's online backup while the app is running. For local smoke testing, the stopped-app copy is enough:

```bash
sqlite3 /tmp/gomeet-smoke.db 'pragma integrity_check;'
mkdir -p /tmp/gomeet-smoke-backup
cp /tmp/gomeet-smoke.db /tmp/gomeet-smoke-backup/gomeet.db
test ! -f /tmp/gomeet-smoke.db-wal || cp /tmp/gomeet-smoke.db-wal /tmp/gomeet-smoke-backup/gomeet.db-wal
test ! -f /tmp/gomeet-smoke.db-shm || cp /tmp/gomeet-smoke.db-shm /tmp/gomeet-smoke-backup/gomeet.db-shm
sqlite3 /tmp/gomeet-smoke-backup/gomeet.db 'pragma integrity_check;'
```

Expected: both integrity checks return `ok`.

Restore into a disposable path and boot from it:

```bash
rm -f /tmp/gomeet-restore.db /tmp/gomeet-restore.db-wal /tmp/gomeet-restore.db-shm
cp /tmp/gomeet-smoke-backup/gomeet.db /tmp/gomeet-restore.db
test ! -f /tmp/gomeet-smoke-backup/gomeet.db-wal || cp /tmp/gomeet-smoke-backup/gomeet.db-wal /tmp/gomeet-restore.db-wal
test ! -f /tmp/gomeet-smoke-backup/gomeet.db-shm || cp /tmp/gomeet-smoke-backup/gomeet.db-shm /tmp/gomeet-restore.db-shm
GOMEET_ADDR=:8081 GOMEET_DB_PATH=/tmp/gomeet-restore.db go run ./cmd/gomeet
```

In another terminal:

```bash
curl -i http://localhost:8081/healthz
curl -i -c restore-cookies.txt \
  -H 'Origin: http://localhost:8081' \
  -d 'email=admin@example.com&password=change-me' \
  http://localhost:8081/login
curl -i http://localhost:8081/app/pages/default/workspace -b restore-cookies.txt
```

Expected: health check works, login works, and smoke events/bookings are visible in the restored workspace.

## Final Gate

Run the full Go test suite before considering the smoke run complete:

```bash
go test ./...
```

Record these results in release/deploy notes:

- Commit or build identifier.
- Browser used for UI checks.
- Whether SMTP was no-op or real.
- Calendar sync source used.
- Backup/restore target path.
- `go test ./...` result.
