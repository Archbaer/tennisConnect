# Security model

This file records the trust boundaries, authorization rules and accepted risks
that the safety and account work added. Keep it current when a new private field,
route or background action appears.

## Trust boundaries

- The Go API is the only authority for identity, eligibility, matching,
  moderation, bans, deletion and private-field disclosure.
- PostgreSQL is the source of truth. Exact coordinates, e-mail addresses,
  date of birth and private evidence object keys never leave the server.
  Preset avatar and racquet catalogues use trusted static SVG paths, never
  client-supplied URLs.
- Web Push endpoints are validated to known push-service hosts (https)
  before the server POSTs to them; payloads are generic text only.
  VAPID keys are stable secrets like the email keys.
- Resend receives a magic-link recipient address at send time. Chat-abuse
  evidence screenshots live on the host's private local disk volume and are
  served only to reviewers through short-lived HMAC-signed URLs; no profile
  photo upload or moderation flow remains. Mapbox receives the typed area at
  write time when configured.
- Reviewers are a separate identity in `reviewers`. They do not hold player
  profiles and cannot call player routes with a reviewer cookie.
- The future frontend is untrusted for authorization. It may show or hide a
  control, but the API must enforce the same rule.

## Authentication and session rules

- Player sessions are SHA-256 token hashes; cookies are `HttpOnly`,
  `SameSite=Lax`, and `Secure` outside local HTTP.
- Reviewer sessions are hashed, `HttpOnly`, `SameSite=Strict`, eight hours, and
  are kept in a separate cookie. Review routes also require a TOTP-elevated
  session.
- TOTP secrets are AES-GCM encrypted with a key derived from
  `EMAIL_ENCRYPTION_KEY` under the `reviewer-totp-key-v1` label. Codes are
  30 seconds, six digits, ±1 step, constant-time compared, single-use, and
  limited to five attempts per minute.
- Banned players cannot use player routes. They keep a restricted session only
  for the 14-day appeal endpoints. Deleted players lose all sessions.
- Sign-out and bans revoke the server-side session hash; an HttpOnly cookie
  alone is never authentication.

## Authorization matrix

| Route family | Anonymous | Player | Banned player | Reviewer without MFA | Reviewer with MFA |
| --- | --- | --- | --- | --- | --- |
| Auth link/verify | allowed | allowed | allowed | n/a | n/a |
| Profile, catalogue, location, discovery, Likes you, reactions, matches, blocks | 401 | own data | 403 | n/a | n/a |
| `POST /api/v1/safety/chat-evidence` | 401 | party-only, rate-limited | 403 | n/a | n/a |
| `POST /api/v1/reports` | 401 | allowed, rate-limited | 403 | n/a | n/a |
| `DELETE /api/v1/account`, `GET /api/v1/account/export` | 401 | own account | 403 | n/a | n/a |
| `GET/POST /api/v1/account/appeal` | 401 | 404, no suspension | allowed, one 14-day appeal | n/a | n/a |
| Reviewer auth, enroll, verify | link/verify allowed | n/a | n/a | session only | session only |
| Reviewer report queue/actions | 401 | 401 | 401 | 403 | allowed |

## Private fields

Never return or log: e-mail, date of birth, exact coordinates, postcodes,
Instagram handles outside a live match, raw private-evidence object keys,
provider credentials, TOTP secrets or codes, report details to a target,
reporter identity to a reviewer, report counts, ban status of another player,
or reviewer evidence URLs after their five-minute lifetime.

## Likeness identity, Likes you and reactions

- Profile writes require an explicit catalogue `avatar_id` and zero to three
  unique, valid racquet IDs with at most one preferred selection; all changes
  are atomic and invalid catalogue data writes nothing.
- `GET /api/v1/likes/incoming` is owner-scoped, `Cache-Control: no-store`, and
  includes only live, eligible incoming likes (no deleted, banned, blocked,
  matched or already-reacted targets).
- Discover never exposes hidden incoming-like existence before an action.
  `missed_like` is returned only after a successful Discover pass; a
  Likes-you pass returns `passed`, or 409 when the like is no longer pending.
- Reaction outcomes and match creation are server-authoritative under the
  existing pair lock and unique match constraint. Repeated reactions return 409.
- A client shows a reaction scene only after successful persistence for
  `matched`, Discover `missed_like`, or Likes-you `passed`; failures render no
  success scene and refresh the pending-like count. Stale 404/409/410
  responses reload queue state instead of pretending success.
- Preset avatar and racquet catalogue rows point only to versioned static
  assets served from the same origin; no user-controlled asset URL is accepted.

## Report and ban invariants

- One open report per reporter-target pair.
- A report is reviewed once; dismissal and ban write an append-only
  `report_events` row.
- A ban is permanent in V1, sets `users.banned_at`, revokes sessions, deletes
  live matches, and removes the account from discovery, match and Instagram
  reads.
- Same-e-mail registration is rejected for a banned row even after deletion
  cleanup.
- A ban and a simultaneous report/decision are serialised by the report row
  lock and the session delete.

## Chat (opt-in E2E)

- Chat is **off by default** (`profiles.chat_enabled`) and opens per match only after
  both members agree (`matches.chat_state`: none → requested → active | declined;
  declined is terminal, socials flow unchanged). Every transition re-checks
  membership, live accounts and blocks server-side under a row lock.
- **Device-only keys (Option 1):** X25519 + Ed25519 keypairs are generated in the
  browser; private keys exist only as safeword-wrapped (PBKDF2-HMAC-SHA256 ≥600k →
  AES-GCM) blobs in that device's IndexedDB, or exported wrapped backup files.
  The server stores **public keys and fingerprints only**. A recovery-code-wrapped
  copy (ciphertext + salt) may be stored server-side for new-device recovery; the
  recovery code and safeword never leave the client. Forgotten safeword + lost code
  = local history unrecoverable; partners see an identity-changed warning.
- **Blind relay:** messages are AES-GCM envelopes, padded to fixed size buckets
  (256 B–16 KB) so ciphertext length leaks at most a bucket. The server stores
  envelopes until delivery-ack (7-day purge) and **franking receipts for 90 days**:
  SHA-256(ciphertext) + the sender's Ed25519 signature over
  hash‖match‖sender‖seq‖client_ts (v2 also binds the ratchet header). A moderator
  can verify a reported message cryptographically without the server ever holding
  plaintext.
- **Forward secrecy (X3DH + Double Ratchet, #52):** sessions establish via X3DH
  against a signed prekey + one-time prekey bundle (public keys only server-side;
  one-time prekeys consumed atomically, replenished to 100). A DH ratchet steps on
  every direction change and symmetric chains advance per message; message keys are
  single-use and erased, skipped keys bounded (1000). Compromise of the long-term
  identity key alone therefore cannot decrypt past messages, and chains recover
  after a completed DH step. If the bundle is exhausted, establishment falls back
  to the signed prekey only and the UI shows a reduced-protection notice (still
  encrypted; one-time-prekey forward secrecy for the first message is lost until
  replenished). Ratchet headers (dh_pub, prev-chain length, consumed prekey id,
  X3DH ephemeral on the first message) are server-visible metadata.
- **Remaining accepted limits (documented to users):** screenshot authenticity
  remains a human judgement corroborated by franking metadata; metadata
  (participants, timing, IPs, sizes, ratchet headers) is visible to the server;
  local history and session state live in IndexedDB and can be evicted (consent
  doc warns; backup export + `storage.persist()` mitigate identity loss, and
  sessions re-establish after recovery). Unsupported browsers fall back to socials.
- **Contact ban waiver:** contact-detail screening does not apply inside chat
  (product decision 2026-12-09); profile contact-detail screening is unchanged.
  The versioned consent document (`chat-v1`, receipt required to enable/accept)
  states this and the screenshot/strike consequences.
- **Evidence & strikes:** `chat_abuse` reports require screenshot evidence
  (validated/re-encoded private `evidence/` objects, reviewer-presigned URLs
  only). Reviewer uphold: strike 1 sets `users.watchlisted_at` (visible to the
  holder via `/account/safety-notice` + banner); strike 2 bans **and** deletes the
  account, revokes sessions, purges identity keys/envelopes/franking, and records
  the fingerprint in `revoked_identity_fingerprints` (email HMAC already blocks
  re-registration).

## Deletion and export

- Deletion is immediate hiding plus a 30-day recovery boundary. Sign-in within
  the window clears `deleted_at`; after it the hourly cleanup removes the row.
- Cascades remove active account rows (profile, racquet selections, reactions,
  matches, reports and chat identity). Private evidence objects and dormant
  legacy profile-photo files require the separate durable deletion-queue
  workstream; no legacy row or file is destroyed by this cutover without
  explicit approval. Export is owner-only, repeatable-read, and excludes other
  players' private data. It never contains e-mail, DOB, coordinates, evidence
  object keys or signed evidence URLs.
- Backups may retain deleted data for the provider's retention window. The
  documented launch requirement is a 30-day PITR policy.

## Frontend

- The SvelteKit app is static, same-origin with the API, and uses `credentials:
  include`. Bootstrap CSS and Bootstrap Icons are installed locally; no CDN,
  Bootstrap JS or jQuery is loaded. It never reads or writes tokens, other players' private fields, or
  session data in `localStorage`/`sessionStorage`. The single exception is chat:
  safeword-wrapped identity keys and encrypted local history live in IndexedDB on
  the user's own device (never `localStorage`, never uploaded in plaintext).
- User content is rendered through Svelte text interpolation. There is no
  `{@html}` path for a profile, bio, report or message.
- The Go static handler refuses non-GET/HEAD requests, dotfiles, `..` segments
  and any path under `/api/`, `/auth/`, `/reviewer/` or `/healthz`. Unknown API
  paths stay 404 instead of returning `index.html`.
- Authorization remains server-side. A hidden button is not a permission check;
  every mutation is re-authorized by the API.
- Playwright builds the static app and serves it through the Go API from
  `WEB_DIR=web/build` on one origin, with desktop Chromium, desktop WebKit and
  mobile Chromium projects against the real API and PostgreSQL. Coverage
  includes preset identity persistence, catalogue assets, both reaction queues
  and outcomes, reduced motion, keyboard/dialog focus, 320px layout, offline,
  authorization, CSP and light/dark serious/critical axe checks. Real iOS Safari
  and Android Chrome device passes remain manual launch gates.

## Deployment

- The image is distroless, non-root, with no shell or Node runtime.
- Secrets come from the host `.env` (chmod 600, never committed).
  `EMAIL_ENCRYPTION_KEY` and `EMAIL_HMAC_KEY` are stable; rotating them breaks
  account lookup and reviewer TOTP.
- Private chat-abuse evidence sits on a private local volume
  (`PHOTO_DIR=/data/photos` kept for config compatibility), served only via
  short-lived HMAC-signed reviewer URLs. Postgres binds no host port (Compose
  network only). No CD exists. `main` does not deploy.

## Accepted risks

- Signed evidence URLs issued before a ban, block or deletion remain valid
  until their five-minute expiry. Revocation would require a proxy or much
  shorter TTL.
- TOTP is the V1 reviewer second factor. Passkeys resist phishing better and are
  deferred until a reviewer UI exists.
- The 72-hour review target is a due timestamp and queue sort, not an automatic
  enforcement worker. Overdue reports stay visible.
- Reviewer bans have no unban or appeal-decision endpoint in V1; appeals are
  stored for a later manual process.
- Production dense-city load and the one-hour 50 RPS soak remain unproven. The
  committed load gate is local and environment-gated.
- CD is deferred; `main` deploys nothing automatically.
- The static app uses SvelteKit build-time script hashes plus a Go
  `frame-ancestors 'none'` header. `style-src` keeps `'unsafe-inline'` because
  Svelte emits inline style attributes. Avatar, racquet and evidence URLs are
  same-origin, so no external image source is needed.
- Playwright covers desktop Chromium, desktop WebKit and mobile Chromium.
  Real iOS Safari and Android Chrome device passes remain manual launch gates.

## Verification record, 2026-12-28

- `go test -race -count=2 -shuffle=on ./...` against PostgreSQL: all packages pass.
- `go vet ./...`, `gofmt -l .`, `go mod verify`, `go mod tidy -diff`, `go build ./...`: clean.
- Migration CI script: all migrations applied from an empty schema twice; exact table set matched.
- `npm run check`: 0 errors, 0 warnings; `npm run test`: 51 tests pass; `npm run build`: static build passes.
- `npm run test:e2e`: 175 Playwright tests pass across desktop Chromium, desktop WebKit and mobile Chromium (175 includes identity/catalogue, real-API queues, outcome animation/reduced motion/focus, 320px, axe light/dark, CSP and legacy photo-route 404 checks).
- `npm audit --omit=dev --audit-level=high`: 0 vulnerabilities.
- Required CI checks on PR #109 all pass (`verify`, `lint`, `build`, `test-nodb`, `web`, `migrations`, `security`, `dependency-review`).
- Independent Oracle privacy/auth/matching/animation review: confirmed findings fixed with regression tests (degenerate CSS playback, Likes-you Safety, Discover detail outcomes, focus restoration, Escape cancel, safety badge refresh, docs wording).
- Production load/dense-city soak, real iOS Safari and Android Chrome device passes, and the VM backup/restore drill are not covered by this record. See `docs/deploy.md`.

## Verification before merge

- `go test -race -count=2 -shuffle=on ./...` against the PostgreSQL test database.
- `go vet ./...`, `gofmt`, `go mod verify`, `go mod tidy -diff`.
- `govulncheck ./...` and `gitleaks detect --source .`.
- Route matrix above exercised by tests, including IDOR and cross-user reads.
- No new secret, raw e-mail, coordinate or report detail in logs.
- Structured logs use a fixed schema, server-generated request IDs, stdout only
  and pseudonymous actor references; see `docs/operations/logging.md`.
