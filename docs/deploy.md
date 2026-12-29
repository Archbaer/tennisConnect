# Deployment notes

Single-host shape (specs/005): one VM running `compose.prod.yaml` —
Caddy (TLS) → Go api (image carries the static SvelteKit build) → vanilla
PostgreSQL. No managed cloud services. CD is described below: CI-green
merges to `main` auto-deploy via GHCR + SSH; nothing deploys from a
red or unmerged build.

## Target host

- **Oracle Cloud Always Free, A1 Flex (ARM64)**, home region `uk-london-1`
  (home region is immutable — choose it once at signup). Initial shape
  1 OCPU / 6 GB; the allowance (1,500 OCPU-h / 9,000 GB-h per month) also
  covers 2 OCPU / 12 GB. The stack is budgeted to fit 1 GB RAM regardless.
- Ubuntu ARM64 with Docker Engine + Compose plugin. No Go/Node toolchains
  on the host: images are built elsewhere and transferred.
- Risks accepted: `Out of host capacity` when creating A1 instances (retry
  across availability domains), and Oracle's idle-instance reclamation for
  quiet Always Free VMs. Mitigate with an external uptime ping to
  `/healthz` (also your dead-man's switch). Fallback if reclaimed or
  unavailable: Hetzner CPX02 (1 CPU / 1 GB, ~€5.49/mo) runs the same stack.
- Provisioning as code: `deploy/oracle/` (cloud-init + Terraform), runbook in
  `docs/oracle-setup.md`.

## Image and CD

CI publishes the image to GHCR on every push to `main` (public package,
free): `ghcr.io/archbaer/tennisconnect:latest` and `:sha-<short>`.
The separate `Deploy` workflow (`.github/workflows/deploy.yml`) runs
automatically after CI succeeds on `main`: it SSHes to the host, syncs
`compose.prod.yaml`, `Caddyfile`, `migrations/` and `scripts/` (never
`.env`), then runs `scripts/deploy.sh` — backup first, pull, apply only
untracked migrations (tracking table `deploy_migrations`), restart,
`/healthz` smoke, and roll the api image back to the previous tag on
failure. Manual dispatch (`workflow_dispatch`) redeploys or rolls back
to a chosen tag. Merging to `main` deploys nothing unless CI on that
merge is green.

Host secrets required by the deploy workflow (repo Settings → Secrets):
`DEPLOY_HOST`, `DEPLOY_USER`, `DEPLOY_SSH_KEY` (dedicated key for a
docker-group user), and optionally `DEPLOY_KNOWN_HOSTS` (else the
workflow falls back to `ssh-keyscan`). Until these are set the workflow
skips with a warning. The image is the existing multi-stage distroless
build; `WEB_DIR=/app/web/build` is baked in — do not mount over it.
Manual emergency deploy remains possible: `TC_IMAGE=… bash
scripts/deploy.sh` on the host.

## First deploy

1. Point the domain's DNS A record at the VM. `TC_DOMAIN` in `.env` must be
   that name for Caddy automatic HTTPS; `APP_BASE_URL=https://<domain>`.
2. Create `.env` from `.env.example` on the host, `chmod 600`. Generate the
   two 32-byte keys once (`openssl rand -base64 32`) and **never rotate
   them casually**: `EMAIL_ENCRYPTION_KEY` decrypts stored addresses,
   `EMAIL_HMAC_KEY` backs account lookup and reviewer TOTP. Set a real
   `RESEND_API_KEY` in production — without it, magic links are logged
   instead of emailed (staging/local only).
3. `docker compose -f compose.prod.yaml up -d`, then apply migrations with
   the deploy script (the only migration applier in production):
   `TC_IMAGE=tennis-connect:latest bash scripts/deploy.sh` (locally built
   image) or trigger the Deploy workflow with the GHCR tag. Migrations
   apply in filename order inside per-file transactions recorded in
   `deploy_migrations`. (`compose.yaml` for local dev still uses the
   Postgres entrypoint mount.)
4. Smoke: `curl --fail https://<domain>/healthz` and `curl -o /dev/null -w
   '%{http_code}' https://<domain>/` (expect `ok`, `200`). Register a test
   account, save a preset portrait and area, and confirm Discover shows a Club
   card and Likes you opens without errors. No profile-photo approval step exists.

## Upgrades

1. `scripts/backup.sh` first.
2. `TC_IMAGE=<new-tag> bash scripts/deploy.sh` — it backs up, pulls,
   applies only untracked migrations, restarts, smokes, and rolls the
   api image back on failure. Manual `psql` application bypasses the
   tracker and must be followed by inserting the filename into
   `deploy_migrations`.

## Backups and restore

Nightly (host cron): `scripts/backup.sh` writes `pg_dump` + private
evidence-volume tarball to `./backups/` (14-day local retention; the `photos`
volume/file names are retained for compatibility). **Copy `./backups`
off-box** (e.g. the Oracle Object Storage 20 GB always-free tier) — the VM
is a single point of failure. Restore drill:

```sh
docker compose -f compose.prod.yaml down
docker volume rm tennis-connect_pgdata tennis-connect_photos
docker compose -f compose.prod.yaml up -d db   # then scripts/deploy.sh applies migrations
gunzip -c backups/db-<ts>.sql.gz | docker compose -f compose.prod.yaml exec -T db \
  psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1
tar xzf backups/photos-<ts>.tar.gz -C /var/lib/docker/volumes/tennis-connect_photos/_data
docker compose -f compose.prod.yaml up -d
```

Drill this before launch and after any
backup-script change.

## Runtime shape (1 GB budget)

- Postgres tuned in `compose.prod.yaml`: `shared_buffers=32MB`,
  `max_connections=25`, `work_mem=4MB`. Go pool MaxOpen=5/MaxIdle=2.
- Private chat-abuse evidence lives in the `photos` volume
  (`PHOTO_DIR=/data/photos`, legacy names retained), served only to reviewers
  via the API at `GET /api/v1/photo-file` with HMAC-signed short-lived URLs.
  Preset avatar/racquet SVGs ship inside the static build; there is no player
  photo upload or approval gate.
- Safety review is the human reviewer queue for reports and chat evidence;
  failed evidence checks or reviewer operations fail closed.
- Logs are structured JSON to stdout (`docker logs`). Never log e-mail,
  tokens, exact coordinates, report details, TOTP codes or credentials;
  the unset-Resend log mailer is the one deliberate exception and must not
  be used in production.

## Headers

The API sets `Cache-Control: no-store` and `Referrer-Policy: no-referrer`
on private responses. The static handler sets `nosniff`, `no-referrer`, a
restrictive `Permissions-Policy`, and `Content-Security-Policy:
frame-ancestors 'none'; base-uri 'none'`. SvelteKit adds a build-time
hash-based CSP meta tag; `style-src` includes `'unsafe-inline'` for Svelte
style attributes. Evidence and preset asset URLs are same-origin
(`/api/v1/photo-file`), so no external image/connect source needs pinning.
Add HSTS only after the production domain is stable; a preload mistake is hard
to undo.

## Launch gates still open

- One-hour 50 RPS soak against the 1 GB budget (idle stack measured
  <600 MB in spec 005 verification; sustained load still unproven).
- Restore drill above executed once on the real VM.
- iOS Safari and Android Chrome manual pass (chat crypto especially); CI
  covers desktop Chromium, desktop WebKit and mobile Chromium plus axe.
- CD is live in-name only until the VM exists: set the `DEPLOY_*`
  secrets and the first green merge to `main` performs the first
  deploy (host must already have `.env`, Docker, and the synced files
  from a manual first pass — see First deploy).

## Local smoke test (no VM)

```sh
docker compose up -d database
docker build -t tennis-connect .
docker run --rm -p 8080:8080 --add-host=host.docker.internal:host-gateway \
  --env-file .env -e WEB_DIR=/app/web/build tennis-connect
curl --fail http://localhost:8080/healthz
```

The server refuses invalid configuration, an unavailable database, or a
`WEB_DIR` without `index.html`.
