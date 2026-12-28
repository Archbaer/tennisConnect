#!/usr/bin/env bash
# Nightly single-host backup (spec 005): pg_dump + private evidence volume tarball into
# ./backups, 14-day local retention. Copy ./backups off-box (e.g. Oracle
# Object Storage free tier) — local copies alone do not survive host loss.
# Cron example: 17 3 * * * /opt/tennis-connect/scripts/backup.sh >> /var/log/tc-backup.log 2>&1
set -euo pipefail
cd "$(dirname "$0")/.."
# Read one KEY=value from .env without sourcing it (values may contain
# spaces/brackets, e.g. EMAIL_FROM, which break shell parsing).
env_var() { [ -f .env ] && grep -m1 "^$1=" .env | cut -d= -f2-; }
[ -z "${POSTGRES_USER:-}" ] && POSTGRES_USER="$(env_var POSTGRES_USER)"
[ -z "${POSTGRES_DB:-}" ] && POSTGRES_DB="$(env_var POSTGRES_DB)"
export POSTGRES_USER POSTGRES_DB

TS="$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p backups
COMPOSE="docker compose -f compose.prod.yaml"

$COMPOSE exec -T db pg_dump -U "${POSTGRES_USER:-tennisconnect}" -d "${POSTGRES_DB:-tennisconnect}" \
  | gzip > "backups/db-${TS}.sql.gz"

docker run --rm \
  -v tennis-connect_photos:/data/photos:ro \
  -v "$PWD/backups:/backups" \
  alpine tar czf "/backups/photos-${TS}.tar.gz" -C /data/photos .

find backups -name 'db-*.sql.gz' -mtime +14 -delete
find backups -name 'photos-*.tar.gz' -mtime +14 -delete
echo "backup ${TS} done"
