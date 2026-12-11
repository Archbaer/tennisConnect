#!/usr/bin/env bash
# Host-side deploy (spec 007): backup -> pull -> migrate (tracked) -> up ->
# smoke -> record state. Rolls the api image back to the previous tag on
# any failure. Migrations are forward-only: no DB rollback is attempted.
# Usage: TC_IMAGE=ghcr.io/archbaer/tennisconnect:latest bash scripts/deploy.sh
# Local testing: SKIP_PULL=1 with a pre-loaded local image.
set -euo pipefail
cd "$(dirname "$0")/.."

# Read one KEY=value from .env without sourcing it (values may contain
# spaces/brackets, e.g. EMAIL_FROM, which break shell parsing).
env_var() { [ -f .env ] && grep -m1 "^$1=" .env | cut -d= -f2-; }
[ -z "${POSTGRES_USER:-}" ] && POSTGRES_USER="$(env_var POSTGRES_USER)"
[ -z "${POSTGRES_DB:-}" ] && POSTGRES_DB="$(env_var POSTGRES_DB)"
export POSTGRES_USER POSTGRES_DB
[ -z "${TC_DOMAIN:-}" ] && TC_DOMAIN="$(env_var TC_DOMAIN)"
: "${TC_IMAGE:?TC_IMAGE must be set, e.g. ghcr.io/archbaer/tennisconnect:latest}"
export TC_IMAGE

COMPOSE="docker compose -f compose.prod.yaml"
STATE=.deploy-state
PREV=""
[ -f "$STATE" ] && PREV="$(cat "$STATE")"
DOMAIN="${TC_DOMAIN:-localhost}"

rollback() {
  echo "!! deploy failed" >&2
  if [ -n "$PREV" ]; then
    echo "!! rolling api back to ${PREV}" >&2
    TC_IMAGE="$PREV" $COMPOSE up -d api || true
  else
    echo "!! no previous tag recorded; nothing to roll back to" >&2
  fi
}
die() { echo "!! $*" >&2; rollback; exit 1; }

echo "==> backup"
./scripts/backup.sh || die "backup failed, aborting deploy"

echo "==> pull ${TC_IMAGE}"
if [ "${SKIP_PULL:-}" != "1" ]; then
  $COMPOSE pull api || die "image pull failed"
fi

echo "==> database up"
$COMPOSE up -d db || die "db failed to start"
for _ in $(seq 1 30); do
  $COMPOSE exec -T db pg_isready -U "${POSTGRES_USER:-tennisconnect}" >/dev/null 2>&1 && break
  sleep 2
done

psql_db() { $COMPOSE exec -T db psql -U "${POSTGRES_USER:-tennisconnect}" -d "${POSTGRES_DB:-tennisconnect}" -v ON_ERROR_STOP=1 "$@"; }

echo "==> migrations"
TRACKING="$(psql_db -tA -c "SELECT to_regclass('public.deploy_migrations') IS NOT NULL" | tr -d '[:space:]')"
if [ "$TRACKING" != "t" ]; then
  psql_db -c "CREATE TABLE deploy_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())" >/dev/null
  USERS="$(psql_db -tA -c "SELECT to_regclass('public.users') IS NOT NULL" | tr -d '[:space:]')"
  if [ "$USERS" = "t" ]; then
    # Entrypoint applied everything on first boot; seed the tracker.
    for f in migrations/*.sql; do
      psql_db -c "INSERT INTO deploy_migrations (name) VALUES ('$(basename "$f")') ON CONFLICT DO NOTHING" >/dev/null
    done
    echo "seeded migration tracker from entrypoint-applied schema"
  fi
fi
APPLIED="$(psql_db -tA -c "SELECT name FROM deploy_migrations ORDER BY name")"
for f in migrations/*.sql; do
  name="$(basename "$f")"
  case "$(printf '%s\n' "$APPLIED")" in
    *"$name"*) continue ;;
  esac
  echo "applying ${name}"
  psql_db -f - < "$f" >/dev/null || die "migration ${name} failed"
  psql_db -c "INSERT INTO deploy_migrations (name) VALUES ('${name}') ON CONFLICT DO NOTHING" >/dev/null
done

echo "==> up"
$COMPOSE up -d || die "compose up failed"

echo "==> smoke https://${DOMAIN}/healthz"
ok=""
for _ in $(seq 1 12); do
  if curl -fsSk "https://${DOMAIN}/healthz" >/dev/null 2>&1; then ok=1; break; fi
  sleep 5
done
[ -n "$ok" ] || die "smoke check failed"

printf '%s\n' "$TC_IMAGE" > "$STATE"
echo "deployed ${TC_IMAGE} (previous: ${PREV:-none})"
