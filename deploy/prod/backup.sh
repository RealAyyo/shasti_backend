#!/bin/sh
# postgres:16 (Debian). Run daily at 03:00 UTC, or use "once" on demand.
set -eu
umask 077
export LC_ALL=C PGCONNECT_TIMEOUT=5

mode=${1:-run}
case "$mode" in
    run|once|health|scheduled) ;;
    *) echo "usage: backup.sh [run|once|health]" >&2; exit 2 ;;
esac

if [ "$(id -u)" -eq 0 ]; then
    if [ "$mode" != health ]; then
        chown postgres:postgres /backups
    fi
    exec gosu postgres /bin/sh "$0" "$mode"
fi

if [ "$mode" = run ]; then
    trap 'exit 0' INT TERM
    while :; do
        # A separate shell keeps errexit effective inside failed backup jobs.
        if /bin/sh "$0" scheduled; then
            sleep 60 &
        else
            echo "SHASTI backup failed, retrying in 30 seconds" >&2
            sleep 30 &
        fi
        wait "$!"
    done
fi

archives() {
    find /backups -maxdepth 1 -regextype posix-extended -type f -size +0c \
        -regex '/backups/shasti-[0-9]{8}T[0-9]{6}[.][0-9]{9}Z[.]dump' | sort -r
}

if [ "$mode" != health ]; then
    chmod 0700 /backups
    exec 9>/backups/.lock
    flock -w 30 9
fi

now=$(date -u +%s)
latest=$(archives | head -n 1)
last=0
if [ -n "$latest" ]; then
    last=$(stat -c %Y "$latest")
fi
if [ "$mode" = health ]; then
    [ "$last" -le "$now" ] && [ "$((now - last))" -le 93600 ] || exit 1
    exec pg_restore --list "$latest" >/dev/null
fi

# Catch up after downtime without filling the volume on every restart.
slot=$(( (now - 3 * 3600) / 86400 * 86400 + 3 * 3600 ))
if [ "$mode" = scheduled ] && [ "$last" -ge "$slot" ]; then
    exit 0
fi

# Do not publish an empty database during the first application migration.
ready=$(psql -XAtqw -v ON_ERROR_STOP=1 -d "${PGDATABASE:?}" \
    -c "SELECT to_regclass('public.games') IS NOT NULL AND EXISTS (SELECT FROM public.schema_versions)")
[ "$ready" = t ] || exit 1

tmp=$(mktemp /backups/.shasti-XXXXXXXXXX)
trap 'rm -f -- "$tmp"' 0
trap 'exit 1' HUP INT TERM
pg_dump -w -Fc --no-acl --lock-wait-timeout=5s -d "$PGDATABASE" -f "$tmp"
# Decode all data blocks, including the table contents, before publishing.
pg_restore --exit-on-error --file=/dev/null "$tmp"
target="/backups/shasti-$(date -u +%Y%m%dT%H%M%S.%NZ).dump"
[ ! -e "$target" ] || exit 1
touch "$tmp"
mv -- "$tmp" "$target"
trap - 0

# Only completed, strictly named archives are eligible for rotation.
archives | tail -n +8 | while IFS= read -r old; do
    rm -- "$old"
done
printf '%s\n' "$target"
