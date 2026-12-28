# Final UI — Court side v2

**Status:** implemented and current (updated 2026-12-28). Supersedes the visual
decisions in `court-side-theme.md` and the layout/photo-flow assumptions in
`v1-ux-spec.md`.

## Direction

Mobile-first club tennis with a preset-identity product: illustrated portraits
and racquet choices replace user photos. The palette follows the court
illustration: grass, chalk, clay and a tennis ball.

No third-party assets, fonts, scripts or analytics. Bootstrap 5.3.9 CSS and
Bootstrap Icons are self-hosted. No Bootstrap JS.

## App shell

- `min-height: 100dvh` column; `main` grows and the footer sits at the bottom on
  short pages.
- Signed-in desktop: left app sidebar (`15rem`) with Dashboard, Matches,
  Discover, Likes you, You and Settings links, a sticky top header with the
  section title/theme toggle, and the private-by-design sidebar footer.
- Signed-in mobile (`<= 991px`): sidebar hidden; fixed bottom tab bar with six
  equal targets (Dashboard, Discover, Likes you, Matches, You, Settings),
  hover-safe 44 px targets, a sliding active indicator and
  `env(safe-area-inset-bottom)`.
- Match reveal (`/matches/[id]/new`): tabs, sidebar and marketing footer are
  hidden for the one-visit reveal screen.
- Signed out: compact top header with brand and Sign in link; footer remains at
  the bottom of the page.
- Likes you shows an own-account pending count badge; Matches shows a new-match
  badge after an un-revealed match is created.

## Palette

The vibrant court palette is defined once in `web/src/app.css` and documented
with final light/dark hex values, usage and measured contrast in
[`palette.md`](./palette.md).

Headline values:

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `--paper` | `#F3F7EE` | `#071B24` | Page background |
| `--surface` | `#FCFDF9` | `#0E2832` | Cards, inputs, sheets |
| `--ink` | `#0B231A` | `#EAF7F0` | Body text |
| `--court` | `#0F5132` | `#2E9B6E` | Primary structure, active nav |
| `--court-deep` | `#0B3D2A` | `#0B2B32` | Footer, reveal, depth |
| `--ball` | `#CCFF00` | `#D4F000` | Primary CTA, active marker, chart line |
| `--ball-ink` | `#0B231A` | `#08201A` | Text on yellow only |
| `--clay` | `#C2511D` | `#C65A28` | Clay highlight and chart secondary |
| `--sky` | `#0E7490` | `#7DD3E8` | Focus ring |

Warm paper/surface and court green carry the layout; optic yellow is reserved
for primary actions, active markers, chart lines and key stat accents; clay is
the secondary highlight and warning colour. Yellow never sits as text on a light
surface. Grass is only scenery.

## Radius and spacing

- Cards and sheets: `28px`.
- Inputs and secondary controls: `14px`.
- Chips: `10px`.
- Buttons and nav pills: `999px`.
- One 1px border; no mixed radii or double borders.
- Discover/detail column: `30rem`. Match list: `42rem`. Forms/settings: `36rem`.
- Page gutters: `1.5rem` mobile, `2rem` desktop.

## Club discovery card

Discover uses the approved **Club card**, not a photo-first Tinder tile:

1. Moderate preset illustrated portrait beside the player's name/age heading
   and a target-aware **Safety** button.
2. Distance/availability summary and wrapping badges for skill, play style and
   format.
3. High-contrast court-green **Availability** panel with the next shared
   Europe/London window and coarse weekday/day-part chips.
4. Real **Sessions played** and **Reliable attendance** stats; new players show
   an honest empty state.
5. Selected racquets with text labels and preferred marker, then optional bio.
6. Native red **Pass**, neutral **View profile**, and green **Like** buttons.
7. Wrapping, 320 px-safe layout; caption/labels never rely on colour alone;
   forced-colours and print-friendly focus styles remain legible.

A portrait load failure falls back to an initials tile; catalogue paths are
server-provided trusted static SVGs.

## Likes you

- Dedicated `/likes` route with a shared Club card deck and title
  “Likes you”.
- Shows unresolved incoming likes from the owner-scoped queue and an
  accessible pending count badge shared with Discover.
- Like computes the authoritative outcome: a reciprocal Like shows the green
  **Match!** scene; any successful Pass shows the red **Passed** scene. Ordinary
  Like advances quietly.
- Empty state: “No pending likes” with a link to Discover. Repeated taps are
  locked while saving; stale 404/409/410 responses reload the queue.

## Reaction outcomes and motion

- A native modal `<dialog>` overlays a wider top-down court with filled 2D
  anatomical athletes, attached rackets with string grids, and curved ball
  flight with trails, bounce/squash, spin and shadow.
- Only these production outcomes animate: `matched` in either queue, Discover
  `missed_like`, and Likes-you `passed`. Ordinary outcomes advance quietly;
  failures never show a success scene.
- Base duration is 3.2 s (CSS + Web Animations API paths); no replay/reset/skip
  controls ship. Escape (`cancel`) is prevented until the result settles, then
  the scene closes and focus returns to the next real player or page heading.
- Reduced motion renders a static result with no spatial ball/character motion
  and advances after 650 ms without relying on animation events.
- Discover detail uses the same outcome scenes and returns to Discover after
  the outcome settles; a match updates the Matches badge without automatic
  navigation to the match reveal.

## Area and profile editing

- Area editing is a focused native dialog (`AreaSheet`) opened from Settings and
  the profile; it contains the coarse area form, geolocation fallback and the
  discovery radius. It never routes an existing player through onboarding.
- Onboarding edits the profile form, area and a ready check; preset portraits and
  racquets are always available without upload or moderation gates.
- Profile edit reuses `ProfileForm` with portrait and racquet pickers, native
  radio/checkbox controls, wrapping layout and a 3-racquet/1-preferred limit.
- Onboarding keeps first-run setup; area editing afterward stays in sheets.

## Settings

- Centered page header and section headings; row actions open focused panels.
- Sections cover profile/card, area and discovery radius, privacy/safety,
  account data export/deletion, email preferences, chat policy and sign out.
- Long privacy prose stays left-aligned for readability.
- No targetless report action.

## Profile

- Preset portrait, display name/age, skill, play style badges, coarse area chip
  and primary actions.
- Completeness/portrait/area/play-time trackers use real stored profile data;
  no photo grid or upload control exists.
- Selected racquets with preferred text marker; play times; **Preview as
  another player** opens the card in a native dialog; **Change area** uses the
  area sheet.

## Player detail and match reveal

- Discover cards link to `/discover/[id]?radius=...`; the detail endpoint reuses
  server-side visibility predicates and returns exact play-time slots only while
  the player is visible.
- The detail screen presents the portrait, badges, stats, availability, racquets
  and pinned reactions, with target-aware Safety dialog and reaction scene
  support.
- `/matches/[id]/new` remains a dedicated one-visit reveal screen if opened:
  court-deep/ball-yellow surface, focused heading and polite match announcement;
  Instagram stays off that screen.
- Match actions update the in-memory unrevealed count so the Matches nav
  accessible name gains “, new match” without extra polling.

## Safety actions

Every report or block action has a target and visible name.

- Discover card and Likes you card: **Safety** button.
- Player detail: Safety button.
- Match row: safety button beside the row link.
- Match detail: Report and Block buttons with the player's name.
- Discover and Likes both open the real `SafetyDialog`; local card removal occurs
  only after the report/block API succeeds, and pending-like badges refresh.

The native `<dialog>` repeats the target name, traps focus, closes on Escape and
returns focus to the invoking button. Destructive actions put initial focus on
Cancel. Report categories use the current set (no photo category). The target
UUID never appears in a URL.

## Court background

`web/static/court-hero.svg` is a flat vector court with chalk lines, a clay
racket and a yellow ball. It is used in the landing hero and as a 3.5% opacity
fixed page texture. It is decorative, cached as a local asset, and has no text.

## Motion

- CSS in-page transitions: landing ball bounce, 280 ms page fade-up, 1–2 px card
  lift, mobile tab indicator sweep.
- Reaction scene: 3.2 s outcome choreography plus a short result pause; reduced
  motion shows a static result for 650 ms.
- All spatial motion is disabled under `prefers-reduced-motion`; auto-advance
  handles zero running animations.

## Accessibility

- One `<h1>` per screen; skip link first.
- Six-target mobile tab bar and all card actions use visible text and 44 px
  targets; Pass/View/Like remain available without swipe.
- Portrait images have meaningful labels; decorative rackets/court graphics are
  hidden from assistive technology.
- Focus ring `3px` sky; `scroll-margin` for sticky header, tab bar and pinned
  actions; focus returns after dialogs/reaction scenes.
- Axe serious/critical checks run light and dark across routes; 320/360/390 px
  layouts and reduced-motion flows are covered in Playwright on Chromium, WebKit
  and mobile Chromium.
- Real iOS Safari, Android Chrome, VoiceOver/TalkBack and device zoom/forced
  colour passes remain launch gates.
