# Tennis Connect

Adult-only UK tennis matchmaking. Safety-first Go API, grid-snapped location discovery, preset illustrated identity, private chat-abuse evidence storage, static SvelteKit client — deployed as a single-host stack (spec 005).

## Stack

```mermaid
flowchart LR
  B[Player browser] --> W[SvelteKit static]
  W -->|same-origin cookies| A[Go 1.26 API]
  A --> PG[(PostgreSQL 18 alpine)]
  A --> EV[Private evidence volume<br/>HMAC-signed URLs]
  A --> RS[Resend magic links]
  A --> MB[Mapbox area lookup<br/>optional]
  RV[Human reviewers] --> A
  CI[GitHub Actions: 8 required checks] --> IMG[GHCR arm64 distroless image]
  IMG --> VM[Single VM: Caddy + api + db<br/>compose.prod.yaml]
```

## Core flows

### Preset identity

```mermaid
flowchart LR
  C[Avatar + racquet catalogues] --> S[Versioned static SVGs served by Go]
  C --> P[Profile: one portrait + up to 3 racquets]
  P --> D[Discovery eligible: profile + area]
```

Profiles no longer upload, moderate or display user photos. Every player chooses one of eight illustrated portraits and optional racquets; discovery needs a completed profile and coarse area only.

### Discovery, Likes you and matches

```mermaid
flowchart LR
  E[Profile + area + preset identity] --> G[Snapped lat/lng radius<br/>bbox + haversine]
  G --> F[Gender · age · skill · availability]
  F --> C[Whole-mile Club cards]
  L[Incoming likes] --> Q[Likes you queue]
  C --> R[Like / Pass]
  Q --> R
  R --> O{Server outcome}
  O -->|liked/passed| A[Advance quietly or announced toast]
  O -->|matched| M[Match scene + match]
  O -->|missed_like| X[Missed match scene]
  M --> I[Instagram only on explicit request]
```

Both decks share server-authoritative reaction outcomes (`liked`, `matched`, `passed`, `missed_like`). Production animations run only for a match, a Discover hidden-like miss, or a successful pass in Likes you; ordinary outcomes advance quietly. Reduced-motion users get a static 650 ms result.

### Reaction outcomes and accessibility

| Queue / action | Server outcome | Production behaviour |
| --- | --- | --- |
| Ordinary Like in Discover | `liked` | Record, refresh shared count, advance quietly with toast |
| Reciprocal Like in Discover or Likes you | `matched` | Record match, refresh badge, show green **Match!** scene, then focus next card; no auto-navigation to match reveal |
| Ordinary Pass in Discover | `passed` | Record, refresh shared count, advance quietly with toast |
| Pass on a hidden incoming like in Discover | `missed_like` | Record, refresh count, show red **Missed match** scene, then focus next card |
| Pass in Likes you | `passed` | Record, refresh count, show red **Passed** scene, then focus next card |
| Failure or stale 404/409/410 | error | No success scene; show real error, refresh count and reload stale queue state |

The scene uses a native modal `<dialog>` and cannot be dismissed early with Escape; animations settle before the scene closes and focus returns to the next real player or the page heading. Discover detail uses the same outcome flow and returns to Discover.

### Safety and account

```mermaid
flowchart LR
  R[Report] --> Q[Reviewer queue]
  Q --> D[Dismiss]
  Q --> B[Permanent ban]
  B --> S[Revoke sessions · close matches · hide]
  B --> A[One 14-day appeal]
  DEL[Delete account] --> H[Hide + revoke sessions]
  H --> W[30-day recovery window]
  W --> P[Purge rows · evidence cleanup tracked separately]
```

## Technical decisions

| Decision | Reason |
| --- | --- |
| Go stdlib `net/http`, pgx v5 | Small surface, explicit routing and SQL |
| PostgreSQL 18 source of truth | Snapped lat/lng bbox + haversine, travel and filters run server-side |
| Whole-mile distance buckets | Prevents coordinate triangulation |
| Preset avatar and racquet catalogues | Upload-free identity; trusted static SVG paths; no photo upload or approval gate |
| Private evidence volume + HMAC-signed URLs | Chat-abuse screenshots only; validated and re-encoded; reviewer-only access; keys and paths never exposed |
| Human reviewer safety queue, fail-closed | Reports and chat evidence are reviewed by people; provider failures never auto-approve or auto-ban |
| Static SvelteKit + Bootstrap CSS served by Go | Same-origin cookies, no CORS layer, no CDN |
| Separate reviewer identity + TOTP | No shared admin account; MFA on every review |
| Rebase-only PRs, 8 required checks | Linear history, CI as the merge gate |

## Security invariants

- E-mail, date of birth, exact coordinates and private evidence object keys never leave the server.
- Preset identity uses catalogue IDs only; asset URLs come from trusted server rows.
- Instagram is disclosed only inside a live match, on explicit request.
- Contact details in names and bios fail closed; chat has a documented product waiver.
- Banned accounts lose sessions, matches and discovery visibility; same e-mail cannot re-register.
- Export is owner-scoped and excludes other players' private data and evidence object keys.
- Likes you queue data is own-account only and `no-store`; Discover hides incoming-like existence before an action.
- Private responses are `no-store`; cookies are `HttpOnly`, `SameSite`, `Secure` outside local HTTP.

## Status

| Area | State |
| --- | --- |
| Backend | Shipped: auth, profiles with preset avatars/racquets, location, discovery, Likes you/reactions, matches, safety/account, evidence-only uploads, E2E chat, sessions, digest, Web Push |
| Frontend | Shipped: onboarding, Club discovery cards, Likes you queue, accessible reaction scenes, matches + session booking, profile/settings, safety, chat, account, reviewer console |
| Deployable image | Shipped: multi-stage distroless, non-root, container smoke test |
| Automated tests | Go suite on mandatory PostgreSQL (`-race -count=2 -shuffle=on`), 51 Vitest tests, 175 Playwright tests across desktop Chromium, desktop WebKit and mobile Chromium |
| Production load and dense-city capacity | Unproven on production-like hardware |
| iOS Safari / Android Chrome | Automated desktop Chromium/WebKit and mobile Chromium pass in CI; manual device launch pass still open |
| Backups / restore drill | Nightly backup script shipped; drill on the real VM still open |
| CD | Shipped: green merges to `main` auto-deploy (GHCR + SSH); host provisioning pending |

## Verification

Latest verified on `main` at `7fff1e1` (2026-12-28):

- `gofmt -l .`, `go mod verify`, `go vet ./...`, `go mod tidy -diff`, `go build ./...` — clean
- `go test -race -count=2 -shuffle=on ./...` against PostgreSQL — all packages pass
- `cd web && npm run check && npm run test && npm run build` — 0 diagnostics, 51 tests, build passed
- `npm audit --omit=dev --audit-level=high` — 0 vulnerabilities
- `npm run test:e2e` — 175 passed across Chromium, WebKit and mobile Chromium
- Migration CI script — all migrations applied twice from an empty schema with exact table set
- Independent Oracle privacy/auth/matching/animation review — confirmed findings fixed with regression tests

Real iOS Safari / Android Chrome device passes, production load soak, and the VM restore drill remain launch gates.

## Docs

- [API reference](docs/api.md)
- [Local development](docs/local-development.md)
- [Security model](docs/security.md)
- [Deployment](docs/deploy.md)
- [Pentest scope](docs/pentest-scope.md)
- [CI and branch protection](docs/ci.md)
- [Logging](docs/operations/logging.md)

Current design references:

- [Final UI (Court side v2)](docs/design/final-ui.md) — current Club card, Likes you, reaction scenes and app shell
- [Palette](docs/design/palette.md) — current light/dark tokens

Historical design artifacts:

- [Court side theme](docs/design/court-side-theme.md) — original visual direction; `final-ui.md` wins where they differ
- [V1 UX specification](docs/design/v1-ux-spec.md) — pre-preset-identity/photo-flow artifact; photo upload, moderation and route references are retired
