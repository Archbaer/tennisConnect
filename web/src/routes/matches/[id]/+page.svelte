<script lang="ts">
import Icon from '#lib/Icon.svelte';
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { apiJSON, relativeDate, type Match } from '#lib/api';
  import Avatar from '#lib/Avatar.svelte';
  import ChatPanel from '#lib/ChatPanel.svelte';
  import LoadingSkeleton from '#lib/LoadingSkeleton.svelte';
  import SafetyDialog from '#lib/SafetyDialog.svelte';

  let match: Match | null = null;
  let me = '';
  let matchID = '';
  let handle = '';
  let error = '';
  let copied = '';
  let loading = true;
  let safety: { openReport: () => Promise<void>; openBlock: () => Promise<void> };

  type PlaySession = {
    id: string;
    proposer_id: string;
    starts_at: string;
    status: string;
    my_outcome?: string;
  };
  let sessions: PlaySession[] = [];
  let newStartsAt = '';

  async function loadSessions() {
    try {
      const result = await apiJSON<{ sessions: PlaySession[] }>(`/api/v1/matches/${matchID}/sessions`);
      sessions = result.sessions;
    } catch {
      sessions = [];
    }
  }

  async function proposeSession() {
    if (!newStartsAt) return;
    try {
      await apiJSON(`/api/v1/matches/${matchID}/sessions`, {
        method: 'POST',
        body: JSON.stringify({ starts_at: new Date(newStartsAt).toISOString() })
      });
      newStartsAt = '';
      await loadSessions();
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Could not propose that session.';
    }
  }

  async function playAgain() {
    const input = document.getElementById('session-time') as HTMLInputElement | null;
    input?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    input?.focus();
  }

  async function reportOutcome(id: string, outcome: string) {
    try {
      await apiJSON(`/api/v1/sessions/${id}/outcome`, {
        method: 'POST',
        body: JSON.stringify({ outcome })
      });
      await loadSessions();
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Could not report that outcome.';
    }
  }

  async function actSession(id: string, kind: string) {
    try {
      await apiJSON(`/api/v1/sessions/${id}/${kind}`, { method: 'POST' });
      await loadSessions();
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Could not update that session.';
    }
  }

  onMount(async () => {
    matchID = window.location.pathname.split('/').filter(Boolean).pop() ?? '';
    try {
      const own = await apiJSON<{ user_id: string }>('/api/v1/chat/identity/me');
      me = own.user_id;
    } catch {
      // Chat panel surfaces setup/network problems itself.
    }
    try {
match = await apiJSON<Match>(`/api/v1/matches/${matchID}`);
    await loadSessions();
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'That match is unavailable.';
    } finally {
      loading = false;
    }
  });

  async function showInstagram() {
    try {
      const result = await apiJSON<{ instagram_handle: string }>(
        `/api/v1/matches/${matchID}/instagram`
      );
      handle = result.instagram_handle;
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Instagram is unavailable.';
    }
  }

  async function copyHandle() {
    await navigator.clipboard.writeText(`@${handle}`);
    copied = `Copied @${handle}`;
    setTimeout(() => (copied = ''), 2500);
  }

  async function openSafety(mode: 'report' | 'block') {
    if (mode === 'block') {
      await safety.openBlock();
    } else {
      await safety.openReport();
    }
  }
</script>

<svelte:head>
  <title>Match · Tennis Connect</title>
</svelte:head>

<section class="page narrow stack">
  {#if loading}
    <LoadingSkeleton variant="match" />
  {:else if error && !match}
    <div class="alert alert-danger stack" role="alert">
      <p class="mb-0">{error}</p>
      <a class="btn btn-outline-danger align-self-start" href="/matches">Back to matches</a>
    </div>
  {:else if match}
    <a class="back" href="/matches"><Icon name="arrow-left" /> Matches</a>

    <header class="page-head">
      <div class="match-head">
        <Avatar name={match.display_name} src={match.photo_urls[0] ?? ''} size="md" decorative />
        <div>
          <p class="kicker">Mutual match</p>
          <h1 class="mb-1">{match.display_name}</h1>
          <p class="muted mb-0">Matched {relativeDate(match.matched_at)}</p>
        </div>
      </div>
      <Icon name="people" class="match-icon" />
    </header>

    <section class="kpi-strip" aria-label="Match stats">
      <article class="kpi">
        <h2 class="kpi-label">Visibility</h2>
        <p class="kpi-value small">{match.revealed ? 'Revealed' : 'New'}</p>
        <p class="kpi-delta">{match.revealed ? 'You have both opted in' : 'Open to reveal'}</p>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Instagram</h2>
        <p class="kpi-value small">{match.has_instagram ? 'Shared' : 'None'}</p>
        <p class="kpi-delta">{match.has_instagram ? 'Handle available on request' : 'Not added'}</p>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Photos</h2>
        <p class="kpi-value">{match.photo_urls.length}</p>
        <p class="kpi-delta">Approved photos</p>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Matched</h2>
        <p class="kpi-value small">{relativeDate(match.matched_at)}</p>
        <p class="kpi-delta">Both said yes</p>
      </article>
    </section>

    {#if match.photo_urls.length}
      <div class="photo-grid">
        {#each match.photo_urls as url, index}
          <img
            class="photo"
            src={url}
            alt={`${match.display_name}, photo ${index + 1}`}
            loading="lazy"
            decoding="async"
            width={800}
            height={600}
            onerror={(event) => ((event.currentTarget as HTMLImageElement).hidden = true)}
          />
        {/each}
      </div>
    {/if}

    {#if error}
      <p class="alert alert-danger" role="alert">{error}</p>
    {/if}

    <ChatPanel bind:match {me} />

    <div class="sheet-card stack">
      <div class="d-flex align-items-center justify-content-between">
        <h2 class="mb-0">Book a session</h2>
        <button class="btn btn-sm btn-outline-secondary" onclick={playAgain}>Play again</button>
      </div>
      <p class="muted">Propose a time, get it in your calendar, and play. The other player confirms.</p>
      <div class="d-flex flex-wrap gap-2 align-items-center">
        <label class="visually-hidden" for="session-time">Session date and time</label>
        <input id="session-time" type="datetime-local" bind:value={newStartsAt} />
        <button class="btn btn-primary" onclick={proposeSession} disabled={!newStartsAt}>
          Propose session
        </button>
      </div>
      {#if sessions.length}
        <ul class="stack mb-0 session-list">
          {#each sessions as session}
            <li class="d-flex flex-wrap gap-2 align-items-center justify-content-between">
              <span>
                {new Date(session.starts_at).toLocaleString()} ·
                {session.proposer_id === match.player_id ? `${match.display_name} proposed` : 'You proposed'} ·
                <strong>{session.status}</strong>
              </span>
              <span class="d-flex gap-2">
                {#if session.status === 'proposed' && session.proposer_id === match.player_id}
                  <button class="btn btn-sm btn-primary" onclick={() => actSession(session.id, 'accept')}>Accept</button>
                  <button class="btn btn-sm btn-outline-secondary" onclick={() => actSession(session.id, 'decline')}>Decline</button>
                {/if}
                {#if session.status === 'proposed' || session.status === 'accepted'}
                  <a class="btn btn-sm btn-outline-secondary" href={`/api/v1/sessions/${session.id}/calendar.ics`} download>Add to calendar</a>
                  <button class="btn btn-sm btn-outline-danger" onclick={() => actSession(session.id, 'cancel')}>Cancel</button>
                {/if}
                {#if (session.status === 'proposed' || session.status === 'accepted') && new Date(session.starts_at) < new Date()}
                  {#if session.my_outcome}
                    <span class="muted">You reported: {session.my_outcome === 'played' ? 'played' : session.my_outcome === 'partner_no_show' ? 'partner no-show' : 'you cancelled'}</span>
                  {:else}
                    <button class="btn btn-sm btn-outline-success" onclick={() => reportOutcome(session.id, 'played')}>Played</button>
                    <button class="btn btn-sm btn-outline-warning" onclick={() => reportOutcome(session.id, 'partner_no_show')}>Partner no-show</button>
                    <button class="btn btn-sm btn-outline-secondary" onclick={() => reportOutcome(session.id, 'i_cancelled')}>I cancelled</button>
                  {/if}
                {/if}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    </div>

    <div class="sheet-card stack">
      <div class="d-flex align-items-center gap-2">
        <Icon name="instagram" />
        <h2 class="mb-0">Instagram</h2>
      </div>
      <p class="muted mb-0">
        Shared because you both matched. It is never included in the match list.
      </p>
      {#if handle}
        <p class="instagram mb-0">@{handle}</p>
        <div class="d-flex flex-wrap gap-2">
          <button class="btn btn-primary" onclick={copyHandle} aria-label={`Copy ${match.display_name}'s Instagram handle`}>
            <Icon name="clipboard" /> Copy
          </button>
          <a class="btn btn-outline-secondary" href={`https://instagram.com/${handle}`} target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer">
            Open Instagram
          </a>
        </div>
        <p class="visually-hidden" aria-live="polite">{copied}</p>
      {:else if match.has_instagram}
        <button class="btn btn-primary align-self-start" onclick={showInstagram}>Show Instagram</button>
      {:else}
        <p class="notice mb-0">
          {match.display_name} hasn't added Instagram. If chat is on for both of you, you can talk above — otherwise meet on court at the times above.
        </p>
      {/if}
    </div>

    <div class="sheet-card stack">
      <h2>Safety</h2>
      <p class="muted">Blocking closes the match for both of you and stops new photo and handle access.</p>
      <div class="d-flex flex-wrap gap-2">
        <button class="btn btn-outline-secondary" onclick={() => openSafety('report')}>
          <Icon name="flag" /> Report {match.display_name}
        </button>
        <button class="btn btn-outline-danger" onclick={() => openSafety('block')}>
          <Icon name="slash-circle" /> Block {match.display_name}
        </button>
      </div>
    </div>

    <SafetyDialog
      bind:this={safety}
      targetId={match.player_id}
      targetName={match.display_name}
      onBlocked={() => goto('/matches')}
    />
  {/if}
</section>

<style>
  .back {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    font-weight: 700;
    text-decoration: none;
  }

  .match-head {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    min-width: 0;
  }


  .session-list {
    list-style: none;
    padding-left: 0;
  }

  .instagram {
    font-size: 1.5rem;
    font-weight: 800;
    letter-spacing: -0.02em;
  }
</style>
