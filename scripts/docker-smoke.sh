#!/bin/sh
set -eu

PROJECT=${GOMEET_SMOKE_PROJECT:-gomeet-smoke-$$}
PORT=${GOMEET_SMOKE_PORT:-18080}
BASE_URL="http://127.0.0.1:${PORT}"
PUBLIC_URL=${GOMEET_SMOKE_PUBLIC_URL:-$BASE_URL}
PREBUILT_IMAGE=${GOMEET_SMOKE_PREBUILT_IMAGE:-0}
EXPECTED_IMAGE_ID=${GOMEET_SMOKE_EXPECTED_IMAGE_ID:-}
SMOKE_IMAGE=${GOMEET_IMAGE:-}
MARKER="/data/.docker-smoke-persistence"
TMP_DIR=${TMPDIR:-/tmp}/gomeet-docker-smoke.$$
ARTIFACT_DIR=${GOMEET_SMOKE_ARTIFACT_DIR:-$TMP_DIR}
BACKUP_RESTORE=0
BACKUP_IN_CONTAINER=/data/gomeet-smoke-backup.db
BACKUP_ARTIFACT="$ARTIFACT_DIR/gomeet-smoke-backup.db"
BACKUP_CHECKSUM_ARTIFACT="$BACKUP_ARTIFACT.sha256"
COOKIE_JAR="$TMP_DIR/cookies.txt"
LAST_HEADERS="$TMP_DIR/headers.txt"
LAST_BODY="$TMP_DIR/body.txt"
SMOKE_DAY=${GOMEET_SMOKE_DAY:-$(date -u -d 'next monday + 14 days' +%Y-%m-%d)}
SMOKE_NEXT_DAY=$(date -u -d "$SMOKE_DAY + 1 day" +%Y-%m-%d)
SMOKE_START=${SMOKE_DAY}T09:00:00Z
SMOKE_START_FORM=${SMOKE_DAY}T09%3A00%3A00Z
SMOKE_PAID_START=${SMOKE_DAY}T10:00:00Z
SMOKE_PAID_START_FORM=${SMOKE_DAY}T10%3A00%3A00Z

print_logs() {
    echo "Docker smoke failed; compose status and gomeet logs follow." >&2
    docker compose -p "$PROJECT" ps >&2 || true
    docker compose -p "$PROJECT" logs --no-color gomeet >&2 || true
}

usage() {
    cat <<'USAGE'
Usage: scripts/docker-smoke.sh [options]

Run Docker Compose smoke checks in an isolated project and named volume.

Set GOMEET_SMOKE_PREBUILT_IMAGE=1 with GOMEET_IMAGE and
GOMEET_SMOKE_EXPECTED_IMAGE_ID to smoke an existing image without building.

Options:
  --backup-restore  Export, checksum, and restore a SQLite backup into a fresh volume
  -h, --help        Show this help
USAGE
}

cleanup() {
    status=$?
    if [ "$status" -ne 0 ]; then
        print_logs
    fi
    docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null 2>&1 || true
    rm -rf "$TMP_DIR"
    exit "$status"
}

fail() {
    echo "$1" >&2
    return 1
}

wait_for_health() {
    container_id=$(docker compose -p "$PROJECT" ps -q gomeet)
    if [ -z "$container_id" ]; then
        echo "gomeet container was not created" >&2
        return 1
    fi

    if [ "$PREBUILT_IMAGE" -eq 1 ]; then
        running_image_id=$(docker inspect -f '{{.Image}}' "$container_id")
        if [ "$running_image_id" != "$EXPECTED_IMAGE_ID" ]; then
            echo "running gomeet image ID is $running_image_id, want $EXPECTED_IMAGE_ID for $SMOKE_IMAGE" >&2
            return 1
        fi
        printf 'Docker smoke image identity: image=%s expected=%s running=%s\n' "$SMOKE_IMAGE" "$EXPECTED_IMAGE_ID" "$running_image_id"
    fi

    i=0
    while [ "$i" -lt 45 ]; do
        status=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}missing{{end}}' "$container_id")
        if [ "$status" = "healthy" ]; then
            return 0
        fi
        if [ "$status" = "unhealthy" ] || [ "$status" = "missing" ]; then
            return 1
        fi
        i=$((i + 1))
        sleep 2
    done

    status=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}missing{{end}}' "$container_id")
    if [ "$status" = "healthy" ]; then
        return 0
    fi

    echo "timed out waiting for healthy compose service" >&2
    return 1
}

verify_prebuilt_image_reference() {
    if [ "$PREBUILT_IMAGE" -ne 1 ]; then
        return 0
    fi

    referenced_image_id=$(docker image inspect --format '{{.Id}}' "$SMOKE_IMAGE" 2>/dev/null) || fail "prebuilt smoke image is not available locally: $SMOKE_IMAGE"
    [ "$referenced_image_id" = "$EXPECTED_IMAGE_ID" ] || fail "prebuilt smoke image $SMOKE_IMAGE resolves to $referenced_image_id, want $EXPECTED_IMAGE_ID"
}

compose_up() {
    verify_prebuilt_image_reference

    if [ "$PREBUILT_IMAGE" -eq 1 ]; then
        build_option=--no-build
    else
        build_option=
    fi

    GOMEET_ENV=development \
        GOMEET_HTTP_PORT=$PORT \
        GOMEET_PUBLIC_URL=$PUBLIC_URL \
        GOMEET_SECURE_COOKIES=false \
        GOMEET_EMAIL_WORKER_DISABLED=true \
        GOMEET_EMAIL_WORKER_INTERVAL=30s \
        GOMEET_EMAIL_WORKER_BATCH_SIZE=10 \
        GOMEET_EMAIL_DELIVERY_STALE_TIMEOUT=15m \
        GOMEET_PENDING_PAID_BOOKING_EXPIRY_INTERVAL=0s \
        GOMEET_SMTP_HOST= \
        GOMEET_SMTP_PORT= \
        GOMEET_SMTP_USERNAME= \
        GOMEET_SMTP_PASSWORD= \
        GOMEET_SMTP_FROM= \
        docker compose -p "$PROJECT" up $build_option "$@"
}

compose_run() {
    verify_prebuilt_image_reference
    docker compose -p "$PROJECT" run "$@"
}

request() {
    method=$1
    url=$2
    body=$3
    content_type=$4
    want_status=$5

    rm -f "$LAST_HEADERS" "$LAST_BODY"
    if [ -n "$body" ]; then
        status=$(curl -sS -o "$LAST_BODY" -D "$LAST_HEADERS" -w '%{http_code}' \
            -X "$method" \
            -H "Content-Type: $content_type" \
            -H "Origin: $BASE_URL" \
            -b "$COOKIE_JAR" -c "$COOKIE_JAR" \
            --data "$body" \
            "$url") || fail "curl $method $url failed"
    else
        status=$(curl -sS -o "$LAST_BODY" -D "$LAST_HEADERS" -w '%{http_code}' \
            -X "$method" \
            -b "$COOKIE_JAR" -c "$COOKIE_JAR" \
            "$url") || fail "curl $method $url failed"
    fi

    if [ "$status" != "$want_status" ]; then
        echo "unexpected HTTP status for $method $url: got $status, want $want_status" >&2
        echo "response body:" >&2
        cat "$LAST_BODY" >&2 || true
        return 1
    fi
}

get() {
    request GET "$BASE_URL$1" "" "" "$2"
}

post_form() {
    request POST "$BASE_URL$1" "$2" "application/x-www-form-urlencoded" "$3"
}

put_json() {
    request PUT "$BASE_URL$1" "$2" "application/json" "$3"
}

post_json() {
    request POST "$BASE_URL$1" "$2" "application/json" "$3"
}

header() {
    name=$1
    while IFS= read -r line; do
        case "$line" in
            "$name:"*)
                value=${line#*:}
                value=${value# }
                printf '%s' "$value" | tr -d '\r'
                return 0
                ;;
        esac
    done < "$LAST_HEADERS"
    return 1
}

body_contains() {
    needle=$1
    body=$(cat "$LAST_BODY")
    case "$body" in
        *"$needle"*) return 0 ;;
        *) return 1 ;;
    esac
}

assert_body_contains() {
    needle=$1
    body_contains "$needle" || fail "response body did not contain: $needle"
}

assert_body_lacks() {
    needle=$1
    if body_contains "$needle"; then
        fail "response body unexpectedly contained: $needle"
    fi
}

assert_sql_count() {
    sql=$1
    want=$2
    got=$(docker compose -p "$PROJECT" exec -T gomeet sqlite3 /data/gomeet.db "$sql") || fail "sqlite query failed: $sql"
    [ "$got" = "$want" ] || fail "sqlite query returned $got, want $want: $sql"
}

extract_json_string() {
    key=$1
    sed -n 's/.*"'"$key"'":"\([^"\\]*\)".*/\1/p' "$LAST_BODY" | sed -n '1p'
}

local_path_from_public_url() {
    value=$1
    case "$value" in
        "$PUBLIC_URL"/*) printf '%s' "${value#"$PUBLIC_URL"}" ;;
        /*) printf '%s' "$value" ;;
        *) fail "unexpected URL, want public or local path: $value" ;;
    esac
}

save_admin_managed_user_workspace_member() {
    get "/admin/users" 200
    assert_body_contains "Users &amp; workspaces"
    assert_body_contains "Create login user"

    post_form "/admin/users" "action=create_user&email=member%40example.com&name=Member&password=change-me" 303
    post_form "/admin/users" "action=save_page&page_slug=support&page_name=Support" 303
    post_form "/admin/users" "action=add_member&page_slug=support&user_uid=member%40example.com&role=admin" 303

    get "/admin/users" 200
    assert_body_contains "member@example.com"
    assert_body_contains "Support"
    assert_body_contains "/support"
}

save_workspace_calendar_source() {
    post_form "/app/pages/default/workspace/calendar" "source_name=work&calendar_url=https%3A%2F%2Fcalendar.example%2Fwork.ics&enabled=1" 200
    assert_body_contains "Calendar source saved."
    assert_body_contains "work"
    assert_body_contains "https://calendar.example/work.ics"
}

verify_paid_confirmation() {
    get "/app/pages/default/workspace/bookings/$paid_booking_uid" 200
    assert_body_contains "Booking details"
    assert_body_contains "Pat Docker Paid"
    assert_body_contains "Payment reference/note"
    assert_body_contains "transfer DOCKER-PAID-123"
    assert_body_contains "Payment history"
    assert_body_contains "Reference submitted"

    post_form "/app/pages/default/workspace/bookings/$paid_booking_uid/confirm-payment" "confirm=1" 303
    confirm_location=$(header Location) || fail "manual confirm response did not include Location"
    [ "$confirm_location" = "/app/pages/default/workspace/bookings/$paid_booking_uid" ] || fail "manual confirm redirected to $confirm_location, want booking detail"

    get "/admin/pages/default/bookings?start=${SMOKE_DAY}T00:00:00Z&end=${SMOKE_NEXT_DAY}T00:00:00Z" 200
    assert_body_contains '"uid":"'"$paid_booking_uid"'"'
    assert_body_contains '"status":"confirmed"'
    assert_body_contains '"payment_status":"paid"'
    assert_body_contains '"paid_at":"'

    get "/app/pages/default/workspace/bookings/$paid_booking_uid" 200
    assert_body_contains "confirmed"
    assert_body_contains "paid"
    assert_body_contains "Confirm attempt"
    assert_body_contains "Confirm success"
    assert_body_lacks "/app/pages/default/workspace/bookings/$paid_booking_uid/confirm-payment"

    get "$paid_success_path" 200
    assert_body_contains "Your booking is confirmed"
    assert_body_contains "Payment status: Confirmed/paid"
    assert_body_contains "host has confirmed payment"
    get "$paid_manage_path" 200
    assert_body_contains "Need to make a change?"
    assert_body_contains "Status: Confirmed and paid / payment: Confirmed/paid"

    assert_sql_count "SELECT COUNT(*) FROM email_deliveries WHERE booking_uid = '$paid_booking_uid' AND kind = 'booking_confirmation' AND recipient = 'pat-docker-paid@example.com' AND status = 'pending';" 1
    assert_sql_count "SELECT COUNT(*) FROM email_deliveries WHERE booking_uid = '$paid_booking_uid' AND kind = 'host_payment_confirmed' AND recipient = 'admin@example.com' AND status = 'pending';" 1

    get "/admin/status" 200
    assert_body_contains "Email queue"
}

run_application_smoke() {
    event_body='{
        "event": {
            "host_user_uid": "admin@example.com",
            "name": "Docker Smoke",
            "description": "Automated Docker smoke event",
            "timezone": "UTC",
            "duration_minutes": 30,
            "slot_interval_minutes": 30,
            "buffer_before_minutes": 0,
            "buffer_after_minutes": 0,
            "min_notice_minutes": 0,
            "max_future_minutes": 525600,
            "availability": [{"weekday": "Monday", "start": "09:00", "end": "10:00"}],
            "exceptions": []
        }
    }'

    post_form "/setup" "email=admin%40example.com&name=Admin&password=change-me" 303
    get "/app/pages/default/workspace" 200
    put_json "/admin/pages/default/events/docker-smoke" "$event_body" 200
    save_admin_managed_user_workspace_member
    save_workspace_calendar_source

    get "/pages/default/events/docker-smoke?date=$SMOKE_DAY" 200
    assert_body_contains "Docker Smoke"
    get "/pages/default/events/docker-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_contains "$SMOKE_START"

    post_form "/pages/default/events/docker-smoke/book" "start_at=$SMOKE_START_FORM&customer_name=Ada+Docker+Smoke&customer_email=ada-docker-smoke%40example.com&customer_phone=%2B48123123123&customer_notes=Docker+smoke+booking" 303
    success_path=$(header Location) || fail "booking response did not include Location"
    case "$success_path" in
        /bookings/*/success\?token=*) ;;
        *) fail "unexpected booking success Location: $success_path" ;;
    esac

    booking_uid=${success_path#/bookings/}
    booking_uid=${booking_uid%%/*}
    manage_token=${success_path#*token=}
    manage_path="/bookings/$booking_uid/manage?token=$manage_token"

    get "$success_path" 200
    assert_body_contains "You're booked"
    assert_body_contains "Ada Docker Smoke"
    get "$manage_path" 200
    assert_body_contains "Ada Docker Smoke"
    assert_body_contains "Cancel this booking"
    get "/pages/default/events/docker-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_lacks "$SMOKE_START"

    paid_event_body='{
        "event": {
            "host_user_uid": "admin@example.com",
            "name": "Docker Paid Smoke",
            "description": "Automated Docker paid smoke event",
            "timezone": "UTC",
            "duration_minutes": 30,
            "slot_interval_minutes": 30,
            "buffer_before_minutes": 0,
            "buffer_after_minutes": 0,
            "min_notice_minutes": 0,
            "max_future_minutes": 525600,
            "paid": true,
            "price_cents": 2500,
            "currency": "PLN",
            "payment_ttl_minutes": 120,
            "payment_instructions": "Use transfer reference DOCKER-SMOKE.",
            "availability": [{"weekday": "Monday", "start": "10:00", "end": "11:00"}],
            "exceptions": []
        }
    }'
    put_json "/admin/pages/default/events/docker-paid-smoke" "$paid_event_body" 200
    get "/pages/default/events/docker-paid-smoke?date=$SMOKE_DAY" 200
    assert_body_contains "Docker Paid Smoke"
    assert_body_contains "Payment required"
    get "/pages/default/events/docker-paid-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_contains "$SMOKE_PAID_START"

    paid_booking_body='{
        "start_at": "'"$SMOKE_PAID_START"'",
        "customer_name": "Pat Docker Paid",
        "customer_email": "pat-docker-paid@example.com",
        "customer_phone": "+48123123124",
        "customer_notes": "Docker paid smoke hold"
    }'
    post_json "/pages/default/events/docker-paid-smoke/bookings" "$paid_booking_body" 201
    assert_body_contains '"status":"pending"'
    assert_body_contains '"payment_status":"pending"'
    assert_body_contains '"checkout_url":"/payments/manual/'
    assert_body_contains '"expires_at":"'
    assert_body_contains '"manage_url":"'"$PUBLIC_URL"'/bookings/'
    paid_manage_url=$(extract_json_string manage_url)
    [ -n "$paid_manage_url" ] || fail "paid booking response did not include manage_url"
    paid_manage_path=$(local_path_from_public_url "$paid_manage_url")
    paid_booking_uid=${paid_manage_path#/bookings/}
    paid_booking_uid=${paid_booking_uid%%/*}
    paid_manage_token=${paid_manage_path#*token=}
    paid_success_path="/bookings/$paid_booking_uid/success?token=$paid_manage_token"
    paid_reference_path="/bookings/$paid_booking_uid/payment-reference?token=$paid_manage_token"

    get "$paid_success_path" 200
    assert_body_contains "Your time is held"
    assert_body_contains "Payment status: Waiting for host confirmation"
    assert_body_contains "Use transfer reference DOCKER-SMOKE."
    get "$paid_manage_path" 200
    assert_body_contains "Your time is held"
    assert_body_contains "Payment reference or note"
    post_form "$paid_reference_path" "payment_reference=transfer+DOCKER-PAID-123" 303
    get "$paid_manage_path" 200
    assert_body_contains "transfer DOCKER-PAID-123"
    get "/pages/default/events/docker-paid-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_lacks "$SMOKE_PAID_START"
    verify_paid_confirmation
}

verify_application_persistence() {
    get "/pages/default/events/docker-smoke?date=$SMOKE_DAY" 200
    assert_body_contains "Docker Smoke"
    get "$success_path" 200
    assert_body_contains "You're booked"
    assert_body_contains "Ada Docker Smoke"
    get "$manage_path" 200
    assert_body_contains "Ada Docker Smoke"
    get "/pages/default/events/docker-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_lacks "$SMOKE_START"

    get "/admin/users" 200
    assert_body_contains "member@example.com"
    assert_body_contains "Support"
    get "/app/pages/default/workspace" 200
    assert_body_contains "work"
    assert_body_contains "https://calendar.example/work.ics"

    get "/pages/default/events/docker-paid-smoke?date=$SMOKE_DAY" 200
    assert_body_contains "Docker Paid Smoke"
    assert_body_contains "Payment required"
    get "$paid_success_path" 200
    assert_body_contains "Your booking is confirmed"
    assert_body_contains "Payment status: Confirmed/paid"
    get "$paid_manage_path" 200
    assert_body_contains "Pat Docker Paid"
    assert_body_contains "Status: Confirmed and paid / payment: Confirmed/paid"
    get "/app/pages/default/workspace/bookings/$paid_booking_uid" 200
    assert_body_contains "transfer DOCKER-PAID-123"
    assert_body_contains "Confirm success"
    get "/pages/default/events/docker-paid-smoke/slots?date=$SMOKE_DAY" 200
    assert_body_lacks "$SMOKE_PAID_START"
    assert_sql_count "SELECT COUNT(*) FROM email_deliveries WHERE booking_uid = '$paid_booking_uid' AND kind = 'booking_confirmation' AND recipient = 'pat-docker-paid@example.com' AND status = 'pending';" 1
    assert_sql_count "SELECT COUNT(*) FROM email_deliveries WHERE booking_uid = '$paid_booking_uid' AND kind = 'host_payment_confirmed' AND recipient = 'admin@example.com' AND status = 'pending';" 1
}

run_backup_restore_drill() {
    docker compose -p "$PROJECT" exec -T gomeet rm -f "$BACKUP_IN_CONTAINER"
    docker compose -p "$PROJECT" exec -T gomeet sqlite3 /data/gomeet.db ".backup $BACKUP_IN_CONTAINER"
    docker compose -p "$PROJECT" exec -T gomeet test -s "$BACKUP_IN_CONTAINER"

    docker compose -p "$PROJECT" cp "gomeet:$BACKUP_IN_CONTAINER" "$BACKUP_ARTIFACT" >/dev/null
    test -s "$BACKUP_ARTIFACT"
    (
        cd "$ARTIFACT_DIR"
        sha256sum "$(basename "$BACKUP_ARTIFACT")" >"$(basename "$BACKUP_CHECKSUM_ARTIFACT")"
        sha256sum -c "$(basename "$BACKUP_CHECKSUM_ARTIFACT")"
    )
    docker compose -p "$PROJECT" exec -T gomeet rm -f "$BACKUP_IN_CONTAINER"

    docker compose -p "$PROJECT" down -v --remove-orphans >/dev/null
    backup_artifact_host=$(cd "$(dirname "$BACKUP_ARTIFACT")" && pwd)/$(basename "$BACKUP_ARTIFACT")
    compose_run --rm --no-deps -T --entrypoint sh -v "$backup_artifact_host:/restore/gomeet.db:ro" gomeet -c 'cp /restore/gomeet.db /data/gomeet.db && chmod 0600 /data/gomeet.db'

    integrity=$(compose_run --rm --no-deps -T --entrypoint sqlite3 gomeet /data/gomeet.db 'PRAGMA integrity_check;')
    [ "$integrity" = "ok" ] || fail "restored SQLite integrity_check returned: $integrity"
    foreign_keys=$(compose_run --rm --no-deps -T --entrypoint sqlite3 gomeet /data/gomeet.db 'PRAGMA foreign_key_check;')
    [ -z "$foreign_keys" ] || fail "restored SQLite foreign_key_check returned rows: $foreign_keys"
    compose_run --rm --no-deps -T --entrypoint sh gomeet -c 'test ! -e /data/.docker-smoke-persistence'

    compose_up -d
    wait_for_health

    get "/healthz" 200
    get "/readyz" 200
    docker compose -p "$PROJECT" exec -T gomeet test -s /data/gomeet.db
    verify_application_persistence
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --backup-restore)
            BACKUP_RESTORE=1
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "unknown option: $1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

command -v docker >/dev/null 2>&1 || fail "docker is required"
command -v curl >/dev/null 2>&1 || fail "curl is required"
docker compose version >/dev/null 2>&1 || fail "docker compose is required"
case "$PREBUILT_IMAGE" in
    0|1) ;;
    *) fail "GOMEET_SMOKE_PREBUILT_IMAGE must be 0 or 1" ;;
esac
if [ "$PREBUILT_IMAGE" -eq 1 ]; then
    [ -n "$SMOKE_IMAGE" ] || fail "GOMEET_IMAGE is required when GOMEET_SMOKE_PREBUILT_IMAGE=1"
    [ -n "$EXPECTED_IMAGE_ID" ] || fail "GOMEET_SMOKE_EXPECTED_IMAGE_ID is required when GOMEET_SMOKE_PREBUILT_IMAGE=1"
    verify_prebuilt_image_reference
elif [ -n "$EXPECTED_IMAGE_ID" ]; then
    fail "GOMEET_SMOKE_EXPECTED_IMAGE_ID requires GOMEET_SMOKE_PREBUILT_IMAGE=1"
fi
if [ "$BACKUP_RESTORE" -eq 1 ]; then
    command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required by --backup-restore"
fi

mkdir -p "$TMP_DIR"
mkdir -p "$ARTIFACT_DIR"
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ "$PREBUILT_IMAGE" -eq 1 ]; then
    compose_up -d
else
    compose_up -d --build
fi
wait_for_health

get "/healthz" 200
get "/readyz" 200
docker compose -p "$PROJECT" exec -T gomeet test -s /data/gomeet.db
docker compose -p "$PROJECT" exec -T gomeet sh -c "date > '$MARKER'"
run_application_smoke

docker compose -p "$PROJECT" stop gomeet >/dev/null
compose_up -d
wait_for_health

get "/healthz" 200
get "/readyz" 200
docker compose -p "$PROJECT" exec -T gomeet test -s /data/gomeet.db
docker compose -p "$PROJECT" exec -T gomeet test -s "$MARKER"
verify_application_persistence

if [ "$BACKUP_RESTORE" -eq 1 ]; then
    run_backup_restore_drill
fi

if [ "$BACKUP_RESTORE" -eq 1 ]; then
    echo "Docker smoke passed: compose health, /healthz, /readyz, SQLite file, volume persistence, setup/login, event creation, public booking, paid hold/reference/admin confirmation, notification delivery rows, admin users/workspace/member, iCal source, public URL manage links, booked slot hiding, success/manage pages, app persistence after restart, and host-artifact SQLite backup/restore into a fresh volume with integrity and foreign-key checks verified. Backup artifact: $BACKUP_ARTIFACT; SHA-256: $BACKUP_CHECKSUM_ARTIFACT"
else
    echo "Docker smoke passed: compose health, /healthz, /readyz, SQLite file, volume persistence, setup/login, event creation, public booking, paid hold/reference/admin confirmation, notification delivery rows, admin users/workspace/member, iCal source, public URL manage links, booked slot hiding, success/manage pages, and app persistence after restart verified."
fi
