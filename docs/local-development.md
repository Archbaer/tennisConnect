# Local development

Contributor setup, migrations and local provider configuration.

## Project layout

- `cmd/api` — server entrypoint (`go run ./cmd/api`).
- `internal/app` — route wiring, HTTP server, graceful stop.
- `internal/config` — environment configuration and validation.
- `internal/httpapi` — JSON, error, origin and cache helpers.
- `internal/auth` — magic links, sessions, rate limits, Resend sender.
- `internal/profile` — profile, availability, avatar/racquet catalogues and selections.
- `internal/evidence` — validation/re-encoding for private chat-abuse screenshots.
- `internal/storage` — private evidence files and HMAC-signed reviewer URLs.
- `internal/location` — Mapbox geocoding, home area and travel destination.
- `internal/discovery` — eligibility, filters, whole-mile Club cards and Likes-you queue.
- `internal/textguard` — contact-detail detection shared by profile.
- `internal/saferead` — bounded reader shared by storage and location.
- `internal/testutil` — PostgreSQL test harness and fixtures.
- `migrations/` — operational SQL migrations; `docs/design/` — design artifacts.

## Local backend

Requirements: Go 1.26, Docker, Docker Compose, and OpenSSL.

Start PostgreSQL:

```sh
docker compose up -d database
```

For a database created before the auth migration, apply it once after recreating the container with the updated migration mount:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000002_auth.sql
```

For a database upgrading from the passwordless-auth phase, apply the profile migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000003_profiles.sql
```

For a database upgrading from the profile phase, apply the photos migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000004_photos.sql
```

For a database upgrading from the photos phase, apply the locations migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000005_locations.sql
```

For a database upgrading from the locations phase, apply the matches migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000006_matches.sql
```

For a database upgrading from the matches phase, apply the safety migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000007_safety.sql
```
For a database upgrading from the safety phase, apply the match reveals migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000008_match_reveals.sql
```

For a database upgrading from the match reveals phase, apply the recovery migration once:

```sh
docker compose up -d --force-recreate database
docker compose exec -T database psql --single-transaction --set=ON_ERROR_STOP=1 -U tennisconnect -d tennisconnect -f /docker-entrypoint-initdb.d/000009_recovery_sessions.sql
```

Apply every newer `migrations/*.sql` in filename order (including `000024_identity_and_racquets.sql`, which creates `avatars`, `racquets` and `profile_racquets` and backfills existing profiles to `portrait-01`). Append-only migrations must not be skipped. Profile-photo features were retired in `000024`; `000004_photos.sql` and `000011_photo_processing.sql` remain in the historical chain for rollback/local-upgrade safety while `/api/v1/photos*` intentionally returns 404 and legacy rows/files stay dormant pending explicit cleanup approval.

Create local configuration once. Keep the generated keys stable: replacing them makes existing account lookups and encrypted data unreadable.

```sh
umask 077
{
  printf "%s\n" "DATABASE_URL='postgres://tennisconnect:local-development-only@localhost:5432/tennisconnect?sslmode=disable'"
  printf "%s\n" "APP_BASE_URL='http://localhost:8080'"
  printf "%s\n" "EMAIL_FROM='Tennis Connect <auth@example.com>'"
  printf "%s\n" "RESEND_API_KEY='replace-with-real-resend-key'"
  printf "EMAIL_ENCRYPTION_KEY='%s'\n" "$(openssl rand -base64 32)"
  printf "EMAIL_HMAC_KEY='%s'\n" "$(openssl rand -base64 32)"
  printf "%s\n" "COOKIE_SECURE='false'" "TRUST_PROXY_HEADERS='false'"
} > .env
```

Set a real Resend key in `.env`, then load configuration and run:

```sh
set -a
source .env
set +a
go run ./cmd/api
```

### Signed-in local fixture without cloud keys

`scripts/dev-seed.sh` creates a complete Dev Player and Navya candidate in the
local Docker database, plus a seven-day session. It seeds preset portraits,
racquet selections and an incoming like from Navya so Likes you and both
reaction queues have real data. It refuses to run unless the local database has
the current schema. It prints a browser cookie and a `curl` example; it never
adds a server-side login bypass.

Use the printed cookie in the browser console, or run the analogous SQL only
against the local `tennisconnect` database. Preset avatar and racquet assets are
versioned static files under `web/static/avatars/` and `web/static/racquets/`.

Mapbox geocoding is optional. Set `MAPBOX_ACCESS_TOKEN` to a Mapbox access token to enable area lookup. Without it the server starts normally and `PUT /api/v1/location` and `PUT /api/v1/location/travel` return 503; reads and discovery still serve previously stored areas. Area lookups send the typed area or the browser coordinates to Mapbox and request `permanent=true` results because the centroid and coarse label are stored. Selecting Mapbox as a subprocessor that receives exact coordinates at write time needs the vendor data-protection addendum and a card or enterprise contract for permanent geocoding before launch.

Private chat-abuse evidence is stored in a local directory (`PHOTO_DIR`, default
`./data/photos`; the environment/config names are retained for deployment
compatibility) and served only through short-lived HMAC-signed reviewer URLs.
The directory is always enabled. Set `RESEND_API_KEY` to send real email;
without it the server boots and logs magic links (local/staging only).

Local credentials and insecure cookies are for the local Docker database and HTTP development only. Production requires TLS, secure cookies, secret-managed keys, and a production Resend sender. Trust proxy headers only behind a trusted proxy that appends the real client address.

Email normalization lowercases the domain only. The local part keeps its case because SMTP providers may treat local parts as case-sensitive.

Check database-backed health:

```sh
curl --fail http://localhost:8080/healthz
```

## Frontend

The SvelteKit app lives in `web/`. It is a static build served by the Go API so cookies stay same-origin.

```sh
cd web
npm ci
npm run dev        # http://localhost:5173, proxies /api, /auth and /reviewer/verify to :8080
npm run check
npm run test
npm run build      # writes web/build
cd ..
WEB_DIR=web/build go run ./cmd/api
```

End-to-end tests build the static app and run Playwright against the Go server on
`http://127.0.0.1:4173` with `WEB_DIR=web/build`, not Vite dev. They cover desktop
Chromium, desktop WebKit and mobile Chromium projects. Install browsers once with
`cd web && npx playwright install chromium webkit`, then run `npm run test:e2e`.
The suite resets its own test database fixture before real-API specs.

With `WEB_DIR` set, Go serves the built site at `/` and keeps `/api/`, `/auth/`, `/reviewer/verify` and `/healthz` untouched. Unknown API paths return 404, not the SPA. A missing `index.html` or an invalid directory fails startup. The app never stores tokens or other players' private data in browser storage.
