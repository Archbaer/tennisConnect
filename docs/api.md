# API reference

Endpoint contracts, error behaviour and the committed load gate.

## Authentication API

1. `POST /api/v1/auth/link` with `{"email":"player@example.com"}` sends a sign-in link. Response is `{"message":"check your email"}` for both known and new addresses. Invalid input returns 400, rate limits return 429 with `Retry-After`, and provider/database failures return 503.
2. `GET /auth/verify?token=...` displays a confirmation form without consuming the token.
3. `POST /api/v1/auth/verify` with form field `token` signs in an existing account. New addresses receive a date-of-birth form without consuming the token.
4. `POST /api/v1/auth/register` with form fields `token` and `birth_date=YYYY-MM-DD` creates an adult account. Underage or malformed dates return 400; invalid, expired, or replayed tokens return 401.
5. `GET /api/v1/auth/session` returns 204 for a valid session and 401 otherwise.
6. `POST /api/v1/auth/sign-out` revokes the server session and clears the cookie. A database failure returns 503 and retains the cookie for retry.

Successful sign-in responses contain `{"message":"signed in"}`. Errors use `{"error":"..."}`. The `tennisconnect_session` cookie lasts 14 days and uses `HttpOnly` and `SameSite=Lax`; `Secure` is enabled by default outside local HTTP development. Only SHA-256 session-token hashes are stored server-side.

## Profile API

`GET /api/v1/profile` returns the authenticated player's profile. `PUT /api/v1/profile` creates or replaces it with JSON:

```json
{
  "avatar_id": "portrait-03",
  "racquets": [
    {"racquet_id": "yonex-ezone-98", "preferred": true},
    {"racquet_id": "babolat-pure-drive", "preferred": false}
  ],
  "display_name": "Alex",
  "gender": "woman",
  "skill_level": "intermediate",
  "ranking": "10.5",
  "bio": "Tuesday evening rallies.",
  "gender_preference": "all",
  "min_age": 25,
  "max_age": 45,
  "skill_tolerance": 1,
  "availability": [
    {"weekday": 2, "start": "18:00", "end": "21:00"}
  ]
}
```

`avatar_id` is required and must exist in the avatar catalogue; `racquets` holds zero to three unique catalogue IDs with at most one preferred selection. Invalid or unknown catalogue IDs, duplicate or excess racquets, and multiple preferred selections fail with 400 and write nothing. The profile, avatar and equipment update is one transaction.

`GET /api/v1/profile` returns those fields plus `avatar_url`, `avatar_label` and `racquets` summaries (`id`, `brand`, `model`, `icon_url`, `preferred`). `GET /api/v1/avatars` returns `{"avatars":[{"id","url","label"}]}` and `GET /api/v1/racquets` returns `{"racquets":[{"id","brand","model","icon_url"}]}`, ordered by display order. All three require a session and return `Cache-Control: no-store`. Catalogue URLs are trusted static asset paths from the database, never client-supplied paths.

Weekdays use ISO numbering: Monday 1 through Sunday 7. Times are `Europe/London` local times in 24-hour `HH:MM` format and cannot cross midnight. One to 20 unique slots are required. Skill tolerance 0 means exact skill only; 1 allows adjacent levels. Gender is `woman` or `man`; gender preference is `women`, `men`, or `all`. Ranking is optional. Display names are first-name only: 1-50 characters, letters and combining marks, an apostrophe or hyphen between letters, and at most one internal space; leading, trailing and repeated spaces are rejected. Display names and bios cannot contain contact details. Detection normalises look-alike characters before matching: non-breaking spaces, zero-width characters, full-width and Arabic-Indic digits, and Unicode dashes/dots do not bypass it. Numeric phone/date-shaped candidates with eight or more digits are rejected to avoid ambiguous contact information; write dates with month names instead, such as `29 October 2026`. Rejections return `400 {"error":"bio: contact details are not allowed"}` or, for links and bare domains in the bio, `400 {"error":"bio: links are not allowed; name the club instead"}`; a display-name rejection uses the `display name:` prefix. The matched value is never echoed, and a rejected request writes nothing.

## Private chat-evidence API

Profile-photo upload, list, processing, moderation and signed owner-URL endpoints were removed. `GET/POST /api/v1/photos*` return API 404 (never SPA HTML or image bytes), and discovery no longer requires an approved photo.

`POST /api/v1/safety/chat-evidence` is the only player upload endpoint: multipart `evidence` image (JPEG/PNG/WebP, ≤5 MB and 4 MP after validation) plus a `match_id` form field, session and same-origin protected, party-only, and limited to five uploads per hour under lock. It validates and re-encodes the screenshot, stores it privately under `evidence/`, and returns `201 {"evidence_id":"..."}`. Only reviewers can receive a five-minute presigned `evidence_url` (served by `GET /api/v1/photo-file`, the retained legacy path name); players never receive the URL, object key or storage path. Provider/database failures fail closed with 503 and leave no usable evidence record.

## Location API

All location endpoints require a session and return `Cache-Control: no-store` with `Referrer-Policy: no-referrer`. Coordinates are stored as snapped lat/lon floats on a ~1-mile grid and are never returned by any endpoint, error, cursor or log.

`PUT /api/v1/location` sets the home area and returns `200 {"area_label":"Battersea"}`. The body carries **exactly one** of `{"latitude":51.46,"longitude":-0.16}` (browser position, server-side reverse geocode) or `{"area":"SW11 4NJ" | "Battersea"}` (forward geocode). Requests are UK-only: a non-GB or unresolved area returns 422 and writes nothing; malformed bodies, ranges, or both input forms return 400. Provider timeouts, transport errors, redirects, malformed or oversized responses return 503 and never overwrite the stored area. The stored label comes from the result's own settlement name or its neighbourhood, locality or place context, is trimmed to 1–80 characters, and never contains postcode text; a neighbourhood or place name may legitimately match the typed area.

`GET /api/v1/location` returns `200 {"area_label":"Battersea"}` and, while a travel destination is live, `travel_area_label` plus `travel_expires_at` (RFC 3339). It returns 404 when the player has no area yet. Labels and dates only: no coordinates, no postcodes.

`PUT /api/v1/location/travel` accepts `{"area":"Edinburgh","days":7}` and returns `200 {"area_label","expires_at"}`. It requires an existing home area and otherwise returns `409 {"error":"set your area first"}`. `days` is 1–7 and defaults to 7; a second PUT replaces the destination. `DELETE /api/v1/location/travel` clears only the travel columns, keeps home, and returns 204 whether or not a destination was set (idempotent). A live travel destination wins for up to its expiry; after expiry the home area is effective again without any background sweep. Updating home never clears a live travel destination.

## Discovery API

`GET /api/v1/discovery?radius=10&limit=20&cursor=...` returns `200 {"cards":[{"player":{...}}],"next_cursor":null}`. Each player card carries `player_id, display_name, age, gender, skill_level, bio, play_summary, avatar_id, avatar_url, avatar_label, racquets[], distance_miles, shared_availability[], availability[], next_availability?, competitiveness?, format?, reliability_played` and `reliability_no_shows`. `player_id` is the opaque UUID used by reaction and block requests; it reveals no location or distance. `age` is server-computed from the date of birth; `ranking` is deliberately absent from cards (Q3). `distance_miles` is an integer: `0` means under one mile, otherwise the value is rounded up to the next whole mile. The client maps `0` to "Under 1 mile" and `n` to "n miles". `avatar_url` and `avatar_label` come from the avatar catalogue; every racquet has `id`, `brand`, `model`, `icon_url` and `preferred`.

`GET /api/v1/discovery/{id}?radius=10` returns the same card plus full `availability:[{weekday,start,end}]` only while that player is still visible under the page predicates. Any blocked, passed, matched, reported, deleted, out-of-radius or ineligible target returns 404.

- `radius` is 5–30 whole miles (default 10), converted server-side at 1609.344 metres per mile with a latitude/longitude bounding box filter plus haversine distance; the boundary is inclusive. `limit` is 20–50 (default 20).
- `cursor` is an opaque unsigned base64url `<whole miles>:<uuid>:<radius>` keyset token. Malformed tokens, invalid UUIDs, miles outside `0..radius`, or a radius that differs from the request return 400. A forged cursor only moves the page window; exact distances never leave the server, so a cursor cannot triangulate another player.
- Cards are ordered nearest mile bucket first, then by user id within the same bucket. This is a privacy-driven deviation from exact-distance ordering: two candidates in the same whole-mile bucket are ordered by UUID, not by their sub-mile distance.
- `play_summary` is at most two phrases built from the shared weekly availability: weekday abbreviation plus `morning` (start before 12:00), `afternoon` (before 17:00) or `evening`, de-duplicated and sorted by weekday then part, with a shared part joining all its weekdays ("Tue, Thu evenings", "Mon, Tue, Wed evenings"); at most two phrases are rendered and an empty string is returned when there are no slots. Profile detail exposes exact play-time windows; cards expose coarse day-part labels.
- `availability` holds coarse weekday/day-part labels; `next_availability` is the next shared Europe/London window (`weekday,start,end,date`) or omitted when none exists. `reliability_played` and `reliability_no_shows` are confirmed session-outcome counts (or zero for new players). Cards are `Cache-Control: no-store`.

Discovery eligibility: the viewer needs an adult account, a completed profile (including a valid preset avatar), and an area (recent sign-in is not required). Candidates need an adult account, a profile, an area, no deletion, and activity in the last seven days (strictly after `now() - interval '7 days'`). Both players' gender preferences must include each other, both age ranges must contain the other's age, skill distance must fit `GREATEST` of both tolerances (beginner < improver < intermediate < advanced), and availability must overlap on the same Europe/London weekday. Distinct 409 bodies are `"complete your profile"` and `"set your area"`. No approved-photo gate exists. Self is excluded.

Discovery excludes, server-side and in the same repeatable-read query: the viewer's own row, a block in either direction, an existing match, any target the viewer already reacted to (`like` or `pass`), and any target the viewer has reported (any report status, including dismissed — the reporter's view stays hidden). Those predicates arrived with the reactions/matches and report migrations, so **discovery is safe to expose to a client**. A report only changes the reporter's view: the reported player still sees the reporter unless a separate block or match predicate applies.

`POST /api/v1/reactions` `{target_id, action: "like"|"pass", source: "discover"|"likes"}` returns `{"outcome": "liked"|"matched"|"passed"|"missed_like", "match_id"?: uuid}`. A `like` is `liked`, or `matched` with `match_id` when the target already likes the caller. A `pass` is `passed`, except a Discover pass on a hidden incoming like returns `missed_like` only after the write succeeds. A Likes-you pass requires a live incoming like and otherwise returns 409 `like no longer pending`. A pass is permanent; repeating any reaction for the same target returns 409 and never overwrites the first verdict. Reciprocal likes create exactly one row in `matches` for the canonical `(user_low, user_high)` pair, so concurrent reciprocal likes cannot duplicate it. Reacting across a block in either direction returns 403. Responses are `no-store`.

`GET /api/v1/likes/incoming?limit=20&cursor=...` returns the authenticated player's unresolved incoming likes as `{"cards":[{"player":{...}}],"next_cursor":null,"pending_count":N}` plus the pending count. It returns only live, eligible accounts, excludes existing reactions, matches, blocks, deleted and banned users, and is owner-scoped and `no-store`. Discover does not expose incoming-like existence before an action. The client animates only server outcomes: `matched` in either queue, Discover `missed_like`, and Likes-you `passed`; ordinary outcomes advance quietly, failures render no success scene and refresh the pending-like count, and stale 404/409/410 responses reload queue state.

`GET /api/v1/matches` returns `{"matches":[{match_id, player_id, display_name, matched_at, has_instagram, revealed, avatar_id, avatar_url, avatar_label, racquets[]}]}`, newest first (plus optional `chat_state` and `chat_requested_by`). `GET /api/v1/matches/{id}` returns the same row for one match. `revealed` is per viewer and starts false; `POST /api/v1/matches/{id}/reveal` is participant-only, idempotent and returns 204. A blocked or non-member match returns 404. `player_id` is the other player's opaque UUID for report and block requests. Both are member-only (404 otherwise) and never carry the handle; avatar and racquet fields come from the catalogue and replace the retired `photo_urls`. A matched pair with a soft-deleted account is hidden entirely (404). `GET /api/v1/matches/{id}/instagram` is the only disclosure path and returns `{"instagram_handle": "..."}` — empty when the other player has none.

`POST /api/v1/blocks` `{target_id}` is idempotent and returns 204. Blocking hides the pair in both directions in discovery and Likes you, closes the match for both members (the match list and detail 404), and revokes handle access immediately.

## Web Push

`GET /api/v1/push/public-key` (session) returns the VAPID public key or
503 when unconfigured. `POST /api/v1/push/subscriptions`
`{"endpoint","p256dh","auth"}` registers a device (https push-service
hosts only; upsert by endpoint). `DELETE` with `{"endpoint"}` removes
it. Notifications fire for chat requests, new matches, and session
proposed/accepted/declined; payloads are generic (no message content,
names, or addresses) and dead subscriptions (404/410) are deleted.

## Play sessions

`POST /api/v1/matches/{id}/sessions` `{"starts_at": RFC3339}` proposes a
session (future, ≤60 days); `GET` lists the pair's sessions.
`POST /api/v1/sessions/{id}/accept|decline` (other party, proposed only)
and `POST /api/v1/sessions/{id}/cancel` (either party) transition state
`POST /api/v1/sessions/{id}/outcome` `{"outcome":"played"|"partner_no_show"|"i_cancelled"}`
reports attendance after the session time (409 before it or on
cancelled/declined sessions; re-reporting updates). List responses carry
only the viewer's own `my_outcome`. Confirmed reliability counts
(both-played = played; partner_no_show + own i_cancelled = confirmed
no-show; disputes count nothing) appear on discovery cards and profile detail
as `reliability_played` / `reliability_no_shows`.
(409 on invalid transition). `GET /api/v1/sessions/{id}/calendar.ics`
downloads a generic 90-minute calendar event (no names/locations).
Party-only throughout; non-members and blocked pairs get 404.

## Email digest

`GET/PUT /api/v1/account/email-preferences` (session) reads/sets the
opt-in weekly digest (`{"digest_enabled": bool}`, default off).
`GET /api/v1/account/email-unsubscribe?u=<user>&token=<hmac>` disables
it without login (capability link from digest mail). Digests send
Mondays 09:00 Europe/London from the hourly ticker: counts of new
matches, pending chat requests and received envelopes since the last
digest — never message content. Quiet weeks send nothing.

## Chat API

Opt-in end-to-end encrypted 1:1 chat between matched players (default off; both members must agree). The server is a blind relay: it stores only ciphertext envelopes and Ed25519 franking signatures, never plaintext or private keys. Profile `chat_enabled` (own profile only) gates the feature; match payloads expose `chat_state` (`none|requested|active|declined`, declined is terminal → socials flow unchanged) and `chat_requested_by`.

- `POST /api/v1/chat/consent` `{"version":"chat-v1"}` records agreement to the versioned chat document (agreement also required before enabling chat and before accepting a first request).
- `POST /api/v1/chat/identity` `{"encryption_public_key","signing_public_key"}` (base64url raw X25519/Ed25519, 32 bytes each) publishes or rotates the caller's device identity; requires chat enabled + current consent. Returns the SHA-256 fingerprint.
- `GET /api/v1/chat/identity/me` returns the caller's own `user_id`, `exists`, and — when published — public keys + fingerprint.
- `GET /api/v1/chat/identity/{userId}` returns a matched partner's public keys + fingerprint; non-matches get 404.
- `PUT /api/v1/chat/recovery` stores the caller's recovery-code-wrapped identity blob (`wrapped_key_b64`, `salt_b64`); `GET /api/v1/chat/recovery` returns the caller's own blob (the recovery code itself never reaches the server).
- `POST /api/v1/matches/{id}/chat/request|accept|decline` drives the state machine under a row lock (member + live-account + block checks on every transition). Accept requires the accepter's chat setup complete. A request emails the other member (best-effort).
- `PUT /api/v1/chat/prekeys` `{"signed_prekey":{"public_key","signature"},"one_time_prekeys":[...]}` publishes/replenishes the caller's X3DH bundle (unconsumed inventory capped at 100) and returns `{"one_time_prekey_ids":[...]}` aligned with the submitted keys — clients must key private prekeys by these server IDs.
- `GET /api/v1/chat/bundle/{userId}` (matched-pair gated) returns the partner's identity key, signed prekey + signature, and atomically consumes one one-time prekey (`reduced:true` when exhausted → signed-prekey-only establishment).
- `POST /api/v1/chat/messages` `{"match_id","seq","client_ts","ciphertext_b64","nonce_b64","frank_sig_b64","header_dh_pub"?,"header_pn"?,"header_opk_id"?,"eph_pub"?}` stores one envelope (ciphertext ≤16 KB after client padding, 12-byte nonce, 64-byte Ed25519 franking signature; with a ratchet header the signature also binds `dh_pub|pn`). The server derives the recipient, verifies state/membership and the signature, and stores a franking receipt (90 days) alongside the envelope (purged on ack or after 7 days).
- `GET /api/v1/chat/messages?match_id=` lists undelivered envelopes for the caller; `POST /api/v1/chat/messages/ack` `{"ids":[...]}` deletes delivered ones.

Contact-detail screening does **not** apply inside chat by product decision (2026-12-09) — profile contact-detail screening is unchanged. Chat-abuse reports use category `chat_abuse` and **require** screenshot evidence bound to the match: `POST /api/v1/safety/chat-evidence` (multipart `evidence` image ≤5 MB plus `match_id` form field, party-only, max 5/hour under lock) returns `{"evidence_id"}`; the report (`{"match_id", ...}`) consumes it only when the evidence belongs to that match and the target is the other party. Reviewer `POST /api/v1/reviewer/reports/{id}/uphold`: first proven report sets `users.watchlisted_at` (report status `upheld`); a second proven report bans **and** deletes the account, revokes sessions, purges identity keys/envelopes/franking, and blacklists the identity fingerprint (email HMAC already blocks re-registration). `GET /api/v1/account/safety-notice` returns `{"watchlisted","strikes"}` for the signed-in holder. Reviewer report reads include a 5-minute presigned `evidence_url` when evidence exists; franking verification lets a moderator confirm a reported message's signature/ciphertext hash without the server ever holding plaintext.

## Safety and account API

Reports are the only player-facing safety input. `POST /api/v1/reports` accepts `{"target_id":"...","category":"fake_profile"|"harassment"|"contact_details"|"underage"|"other"|"chat_abuse","details":"optional, max 500","evidence_id":"required for chat_abuse"}` and returns `201 {"report_id","status":"open"}`. (Legacy `inappropriate_photos` rows are migrated to `other`.) The reported player is hidden from the reporter's discovery list and detail immediately, and stays hidden after the report is dismissed. A second open report for the same pair returns 409. Self-reports and unknown, deleted, or banned targets are rejected. Each player may submit five reports per hour; excess requests return 429 with `Retry-After`. Reporter identity is never returned to the target or in the reviewer queue.

A report carries a 72-hour review due time. The queue is reviewer-only:

- `GET /api/v1/reviewer/reports?status=open|upheld|dismissed|banned|all` returns at most 100 reports, oldest due first, with target display name, category, details, status, an `overdue` boolean, and `evidence_url` when the report carries screenshot evidence.
- `GET /api/v1/reviewer/reports/{id}` returns one report (with `evidence_url` when present).
- `POST /api/v1/reviewer/reports/{id}/dismiss` closes the report.
- `POST /api/v1/reviewer/reports/{id}/uphold` proves the report: first strike watchlists the target (visible to them); a second proven report bans and deletes the account and purges chat identity/data (see Chat API).
- `POST /api/v1/reviewer/reports/{id}/ban` permanently bans the target, revokes every session, and closes the report.

Reviews are append-only in `report_events`. A reviewed report cannot be reviewed again (409).

Reviewer accounts are separate from players. Create one with `go run ./cmd/reviewer -email reviewer@example.com` after loading the same `DATABASE_URL`, `EMAIL_ENCRYPTION_KEY` and `EMAIL_HMAC_KEY` as the API. Reviewers sign in through `POST /api/v1/reviewer/auth/link`, `GET /reviewer/verify`, and `POST /api/v1/reviewer/auth/verify`; that session can only enroll TOTP through `POST /api/v1/reviewer/mfa/enroll` and confirm/elevate through `POST /api/v1/reviewer/mfa/verify`. TOTP secrets are encrypted at rest, codes are single-use, and five attempts per minute are allowed. Reviewer sessions last eight hours and use `SameSite=Strict`. Passkeys are deferred; TOTP is the V1 second factor.

A ban is durable: the account disappears from discovery and matches, existing sessions stop working, and the e-mail cannot register again. The banned player can still request a magic link and receives a restricted session that can read `GET /api/v1/account/appeal` and submit one `POST /api/v1/account/appeal` with `{"body":"..."}` inside 14 days of the ban. A second appeal returns 409; a late appeal returns 403. V1 has no unban endpoint.

`DELETE /api/v1/account` hides the account immediately, revokes sessions, and returns `{"recover_until":"..."}`. Signing in during the 30-day window issues a 15-minute recovery-only cookie, not a player session. `GET /api/v1/account/recovery` returns the boundary; `POST /api/v1/account/recovery` restores the account and creates a normal session; `DELETE /api/v1/account/recovery` revokes the recovery cookie and leaves the account scheduled for deletion. Recovery credentials cannot read player routes. After 30 days the hourly cleanup hard-deletes the user row; PostgreSQL cascades remove active account rows (profile, availability, racquet selections, reactions, matches, reports and chat identity). Dormant legacy profile-photo rows/files and private evidence objects require the separate durable cleanup workstream and explicit approval. A banned or deleted account cannot use player endpoints.

`GET /api/v1/account/export` is an authenticated JSON attachment containing the owner's profile, play times, avatar and racquet selections, reactions, matches and reports they made. It excludes e-mail, date of birth, coordinates, other players' Instagram handles, signed evidence URLs, object keys and reports other people made. Exports and every safety response are `Cache-Control: no-store`.

### Performance and load gate

The committed load check is an explicit Go benchmark, not a skipped test:

```sh
DISCOVERY_LOAD=1 DISCOVERY_LOAD_SECONDS=60 TEST_DATABASE_URL='postgres://tennisconnect:local-development-only@localhost:5432/tennisconnect_test?sslmode=disable' \
  go test ./internal/discovery -run '^$' -bench '^BenchmarkDiscoveryLoadGate$' -benchtime=1x -v
```

It seeds 100,000 representative profiles (2% in a London cluster), prints `EXPLAIN (ANALYZE, BUFFERS)`, soaks at 50 RPS for the configured window. Recorded evidence on the local container: 3,000 requests, p95 ≈ 17.5 ms, 0 errors.

This does **not** prove the one-hour 50 RPS soak from the plan, production single-host latency, or multi-instance behaviour. A dense-city seed (about one in seven rows inside 10 miles) measured 137–450 ms per query and roughly 1.9 s p95 at 50 RPS on the same emulated container, so dense-city capacity is not proven; re-measure on production-like hardware before launch.

Create the isolated test database once:

```sh
docker compose exec -T database psql -U tennisconnect -d tennisconnect -c 'CREATE DATABASE tennisconnect_test;'
```

Run all checks, including real database authentication tests:

```sh
test -z "$(gofmt -l .)"
go mod verify
go vet ./...
TEST_DATABASE_URL='postgres://tennisconnect:local-development-only@localhost:5432/tennisconnect_test?sslmode=disable' go test -race ./...
govulncheck ./...
```

Tests reset only the database named `tennisconnect_test`; setup refuses other database names. `PORT` defaults to `8080`. The server refuses invalid configuration or an unavailable database at startup.
