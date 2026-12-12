# Tennis Connect

Adult-only UK tennis matchmaking. Safety-first Go API, grid-snapped location discovery, local private photos, static SvelteKit client — deployed as a single-host stack (spec 005).

## Stack

```mermaid
flowchart LR
  B[Player browser] --> W[SvelteKit static]
  W -->|same-origin cookies| A[Go 1.26 API]
  A --> PG[(PostgreSQL 18 alpine)]
  A --> PH[Local photo volume<br/>HMAC-signed URLs]
  A --> RS[Resend magic links]
  A --> MB[Mapbox area lookup<br/>optional]
  RV[Human reviewers] --> A
  CI[GitHub Actions: 8 required checks] --> IMG[GHCR arm64 distroless image]
  IMG --> VM[Single VM: Caddy + api + db<br/>compose.prod.yaml]
```

## Core flows

### Photo gate

```mermaid
flowchart LR
  U[Upload] --> P[Browser POST]
  P --> V[Validate · strip EXIF · resize · thumbnail]
  V --> Q[Pending — never auto-approved]
  Q --> M{Reviewer}
  M -->|approve| A[Approved]
  M -->|reject| R[Rejected · deleted]
  A --> D[Discovery eligible]
  Q --> X2[Not visible while pending]
```

### Discovery to match

```mermaid
flowchart LR
  E[Profile + area + approved photo] --> G[Snapped lat/lng radius<br/>bbox + haversine]
  G --> F[Gender · age · skill · availability]
  F --> C[Whole-mile cards]
  C --> L[Like / pass]
  L --> M{Mutual like}
  M -->|yes| X[Match]
  X --> I[Instagram only on explicit request]
  M -->|no| C
```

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
  W --> P[Purge rows · delete photo files]
```

## Technical decisions

| Decision | Reason |
| --- | --- |
| Go stdlib `net/http`, pgx v5 | Small surface, explicit routing and SQL |
| PostgreSQL (vanilla, no PostGIS) source of truth | Snapped lat/lng bbox + haversine, travel and filters run server-side |
| Whole-mile distance buckets | Prevents coordinate triangulation |
| Local photo volume + HMAC-signed URLs | API serves bytes auth-gated; keys/paths never exposed |
| Human reviewer moderation, fail-closed | Pending photos are invisible; no automated approval |
| Static SvelteKit + Bootstrap CSS served by Go | Same-origin cookies, no CORS layer, no CDN |
| Separate reviewer identity + TOTP | No shared admin account; MFA on every review |
| Rebase-only PRs, 8 required checks | Linear history, CI as the merge gate |

## Security invariants

- E-mail, date of birth, exact coordinates and photo object keys never leave the server.
- Instagram is disclosed only inside a live match, on explicit request.
- Contact details in names, bios and photo OCR fail closed.
- Banned accounts lose sessions, matches and discovery visibility; same e-mail cannot re-register.
- Export is owner-scoped and excludes other players' private data.
- Private responses are `no-store`; cookies are `HttpOnly`, `SameSite`, `Secure` outside local HTTP.

## Status

| Area | State |
| --- | --- |
| Backend | Shipped: auth, profiles, photos, location, discovery, matches, safety/account, E2E chat, sessions, digest, Web Push |
| Frontend | Shipped: onboarding, discovery, matches + session booking, profile, safety, chat, account, reviewer console |
| Deployable image | Shipped: multi-stage distroless, non-root, container smoke test |
| Production load and dense-city capacity | Unproven on production-like hardware |
| iOS Safari / Android Chrome | Manual pass still open |
| Backups / restore drill | Nightly backup script shipped; drill on the real VM still open |
| CD | Shipped: green merges to `main` auto-deploy (GHCR + SSH); host provisioning pending |

## Docs

- [API reference](docs/api.md)
- [Local development](docs/local-development.md)
- [Security model](docs/security.md)
- [Deployment](docs/deploy.md)
- [Pentest scope](docs/pentest-scope.md)
- [Final UI (Court side v2)](docs/design/final-ui.md)
- [Court side theme](docs/design/court-side-theme.md)
- [UX specification](docs/design/v1-ux-spec.md)
- [CI and branch protection](docs/ci.md)
