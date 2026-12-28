<script lang="ts">
  import { distanceLabel, nextAvailabilityLabel, weekdayLabel, type DiscoveryCard } from '#lib/api';

  type Player = DiscoveryCard['player'];
  let {
    player,
    profileHref,
    busy = false,
    onlike,
    onpass,
    onsafety
  }: {
    player: Player;
    profileHref: string;
    busy?: boolean;
    onlike: () => void;
    onpass: () => void;
    onsafety?: () => void;
  } = $props();

  let shared = $derived(new Set((player.shared_availability ?? []).map((slot) => `${slot.weekday}-${slot.period}`)));
</script>

<article class="club-card" aria-labelledby={`name-${player.player_id}`}>
  <header class="club-head">
    <img class="club-portrait" src={player.avatar_url} alt={`${player.display_name}'s portrait`} width="88" height="88" />
    <div>
      <h2 id={`name-${player.player_id}`} tabindex="-1">{player.display_name}, {player.age}</h2>
      <p class="club-place">{distanceLabel(player.distance_miles)} · {player.availability?.[0] ? 'Near you' : 'Area hidden'}</p>
      <ul class="club-badges" aria-label="Playing style">
        <li class="badge skill">{player.skill_level}</li>
        {#if player.competitiveness}<li class="badge">{player.competitiveness === 'social' ? 'Social' : 'Competitive'}</li>{/if}
        {#if player.format}<li class="badge">{player.format}</li>{/if}
      </ul>
    </div>
    {#if onsafety}
      <button class="club-safety" type="button" onclick={onsafety} aria-label={`Safety options for ${player.display_name}`}>Safety</button>
    {/if}
  </header>

  <section class="club-availability" aria-labelledby={`availability-${player.player_id}`}>
    <h3 id={`availability-${player.player_id}`}>Availability</h3>
    <p class="club-next">{nextAvailabilityLabel(player.next_availability)}</p>
    <ul class="club-slots" aria-label="Shared availability">
      {#each (player.availability ?? []).slice(0, 6) as slot, index (`${slot.weekday}-${slot.period}-${index}`)}
        <li class:shared={shared.has(`${slot.weekday}-${slot.period}`)}>{weekdayLabel(slot.weekday)} {slot.period}</li>
      {/each}
    </ul>
  </section>

  <dl class="club-stats">
    <div><dt>Sessions played</dt><dd>{player.reliability_played ?? 0}</dd></div>
    <div><dt>Reliable attendance</dt><dd>{player.reliability_played ? `${Math.round(100 * (player.reliability_played / (player.reliability_played + (player.reliability_no_shows ?? 0))))}%` : 'New player'}</dd></div>
  </dl>

  <section class="club-equipment" aria-labelledby={`racquets-${player.player_id}`}>
    <h3 id={`racquets-${player.player_id}`}>Racquets</h3>
    {#if player.racquets?.length}
      <ul>
        {#each player.racquets as racquet (racquet.id)}
          <li><img src={racquet.icon_url} alt="" width="30" height="30" /><span><strong>{racquet.brand} {racquet.model}</strong>{#if racquet.preferred} · Preferred{/if}</span></li>
        {/each}
      </ul>
    {:else}
      <p class="club-empty">No racquets listed yet.</p>
    {/if}
  </section>

  {#if player.bio}<p class="club-bio">{player.bio}</p>{/if}

  <div class="club-actions">
    <button class="btn club-pass" type="button" disabled={busy} onclick={onpass}>Pass</button>
    <a class="btn club-view" href={profileHref}>View profile</a>
    <button class="btn club-like" type="button" disabled={busy} onclick={onlike}>Like</button>
  </div>
</article>

<style>
  .club-card { display: grid; gap: 0.85rem; padding: 1rem; border: 1px solid var(--line); border-radius: var(--radius-card); background: var(--surface); box-shadow: var(--tc-shadow-1); }
  .club-head { display: flex; align-items: flex-start; gap: 0.8rem; }
  .club-head > div { flex: 1; min-width: 0; }
  .club-portrait { width: 5.5rem; height: 5.5rem; flex: none; border-radius: 1rem; object-fit: cover; }
  .club-head h2 { margin: 0 0 0.15rem; font-size: 1.55rem; overflow-wrap: anywhere; }
  .club-place { margin: 0; color: var(--muted); font-size: 0.86rem; }
  .club-badges, .club-slots, .club-equipment ul { display: flex; flex-wrap: wrap; gap: 0.35rem; margin: 0; padding: 0; list-style: none; }
  .badge { display: inline-block; padding: 0.25rem 0.55rem; border: 1px solid var(--line); border-radius: 999px; font-size: 0.74rem; font-weight: 800; background: var(--surface-2); }
  .badge.skill { background: var(--ball-face); color: var(--ball-ink); }
  .club-badges { margin-top: 0.4rem; }
  .club-safety { min-height: var(--tap); min-width: var(--tap); border: 1px solid var(--line); border-radius: 50%; background: var(--surface-2); color: var(--ink); font-size: 0.7rem; font-weight: 700; }
  .club-availability { padding: 0.85rem; border: 2px solid var(--court-deep); border-radius: var(--radius-card); background: var(--court-deep); color: var(--on-court, #fff); }
  .club-availability h3 { margin: 0; color: var(--ball); font-size: 0.78rem; letter-spacing: 0.08em; text-transform: uppercase; }
  .club-next { margin: 0.35rem 0 0.6rem; font-size: 1.05rem; font-weight: 800; }
  .club-slots li { padding: 0.25rem 0.45rem; border: 1px solid currentColor; border-radius: 0.45rem; font-size: 0.72rem; }
  .club-slots li.shared { background: var(--ball); color: var(--ball-ink); }
  .club-stats { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0.55rem; margin: 0; }
  .club-stats div { padding: 0.7rem; border-radius: 0.75rem; background: var(--court-deep); color: #fff; }
  .club-stats dt { order: 2; font-size: 0.72rem; font-weight: 500; }
  .club-stats dd { margin: 0 0 0.25rem; color: var(--ball); font-size: 1.3rem; font-weight: 850; }
  .club-equipment h3 { margin: 0 0 0.35rem; color: var(--muted); font-size: 0.75rem; letter-spacing: 0.08em; text-transform: uppercase; }
  .club-equipment li { display: flex; align-items: center; gap: 0.4rem; font-size: 0.82rem; }
  .club-empty, .club-bio { margin: 0; font-size: 0.86rem; }
  .club-actions { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 0.5rem; }
  .club-actions .btn { min-height: var(--tap); padding-inline: 0.4rem; font-weight: 800; }
  .club-pass { background: #8f1d14; color: #fff; }
  .club-like { background: #0b5a34; color: #fff; }
  .club-view { border: 2px solid var(--court-deep); }
  @media (max-width: 360px) {
    .club-card { padding: 0.8rem; }
    .club-portrait { width: 4.3rem; height: 4.3rem; }
    .club-actions .btn { font-size: 0.75rem; }
  }
  @media (forced-colors: active) {
    .club-availability, .club-stats div { border: 2px solid CanvasText; }
  }
</style>
