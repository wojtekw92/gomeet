#!/bin/sh
set -eu

umask 077

BACKUP_DIR=${GOMEET_BACKUP_DIR:-./backups}
RETENTION_DAYS=${GOMEET_BACKUP_RETENTION_DAYS:-14}
TIMESTAMP=$(date -u +%Y%m%d-%H%M%S)
NAME="gomeet-$TIMESTAMP.db"
TMP_BACKUP="$BACKUP_DIR/.$NAME.tmp"
BACKUP="$BACKUP_DIR/$NAME"
CHECKSUM="$BACKUP.sha256"
CONTAINER_BACKUP="/data/.gomeet-backup-$TIMESTAMP.db"

case "$RETENTION_DAYS" in
    ''|*[!0-9]*)
        printf 'GOMEET_BACKUP_RETENTION_DAYS must be a non-negative integer\n' >&2
        exit 2
        ;;
esac

mkdir -p "$BACKUP_DIR"
BACKUP_DIR=$(cd "$BACKUP_DIR" && pwd -P)
WORKSPACE_ROOT=$(pwd -P)
case "$BACKUP_DIR" in
    /|/tmp|/var|/srv|/home|/root|/opt|/usr|/etc|"${HOME:-}"|"$WORKSPACE_ROOT")
        printf 'GOMEET_BACKUP_DIR must be a dedicated backup directory, got %s\n' "$BACKUP_DIR" >&2
        exit 2
        ;;
esac
chmod 0700 "$BACKUP_DIR"

DATABASE_PATH=$(docker compose exec -T gomeet sh -c 'printf %s "$GOMEET_DB_PATH"')
DATABASE_PATH=${DATABASE_PATH:-/data/gomeet.db}
case "$DATABASE_PATH" in
    /data/*) ;;
    *)
        printf 'GOMEET_DB_PATH must be inside /data for Compose backups, got %s\n' "$DATABASE_PATH" >&2
        exit 2
        ;;
esac

cleanup() {
    docker compose exec -T gomeet rm -f "$CONTAINER_BACKUP" >/dev/null 2>&1 || true
    rm -f "$TMP_BACKUP"
}
trap cleanup EXIT INT TERM

docker compose exec -T gomeet sqlite3 "$DATABASE_PATH" ".backup $CONTAINER_BACKUP"
docker compose exec -T gomeet test -s "$CONTAINER_BACKUP"
docker compose cp "gomeet:$CONTAINER_BACKUP" "$TMP_BACKUP" >/dev/null
test -s "$TMP_BACKUP"

backup_host=$(cd "$(dirname "$TMP_BACKUP")" && pwd)/$(basename "$TMP_BACKUP")
integrity=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 -v "$backup_host:/backup/gomeet.db:ro" gomeet 'file:/backup/gomeet.db?mode=ro&immutable=1' 'PRAGMA integrity_check;')
[ "$integrity" = "ok" ] || {
    printf 'SQLite integrity_check returned: %s\n' "$integrity" >&2
    exit 1
}
foreign_keys=$(docker compose run --rm --no-deps -T --entrypoint sqlite3 -v "$backup_host:/backup/gomeet.db:ro" gomeet 'file:/backup/gomeet.db?mode=ro&immutable=1' 'PRAGMA foreign_key_check;')
[ -z "$foreign_keys" ] || {
    printf 'SQLite foreign_key_check returned rows: %s\n' "$foreign_keys" >&2
    exit 1
}

mv "$TMP_BACKUP" "$BACKUP"
chmod 0600 "$BACKUP"
(
    cd "$BACKUP_DIR"
    sha256sum "$NAME" >"$NAME.sha256"
    sha256sum -c "$NAME.sha256"
)

find "$BACKUP_DIR" -maxdepth 1 -type f \( -name 'gomeet-*.db' -o -name 'gomeet-*.db.sha256' \) -mtime "+$RETENTION_DAYS" -delete

printf 'Backup created: %s\n' "$BACKUP"
printf 'Checksum created: %s\n' "$CHECKSUM"
