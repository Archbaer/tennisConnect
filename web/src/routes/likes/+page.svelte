<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { ApiError, apiJSON, type DiscoveryCard, type ReactionOutcome } from '#lib/api';
  import ClubCard from '#lib/ClubCard.svelte';
  import { noteMatchCreated } from '#lib/matchState';
  import { online } from '#lib/offline';
  import { refreshPendingLikes } from '#lib/likesState';
  import ReactionScene from '#lib/reaction/ReactionScene.svelte';
  import { reactionPresentation } from '#lib/reactionOutcome';
  import SafetyDialog from '#lib/SafetyDialog.svelte';
  import LoadingSkeleton from '#lib/LoadingSkeleton.svelte';
  import { showToast } from '#lib/toasts';

  let cards = $state<DiscoveryCard[]>([]);
  let cursor = $state<string | null>(null);
  let loading = $state(true);
  let acting = $state('');
  let error = $state('');
  let status = $state('');
  let heading: HTMLHeadingElement;
  let safetyTarget = $state<DiscoveryCard | null>(null);
  let reactionScene: ReactionScene;
  let safety: SafetyDialog;

  let card = $derived(cards[0]);

  onMount(() => void load(true));

  async function load(reset: boolean) {
    loading = true;
    error = '';
    try {
      const query = new URLSearchParams({ limit: '20' });
      if (!reset && cursor) query.set('cursor', cursor);
      const page = await apiJSON<{ cards: DiscoveryCard[]; next_cursor: string | null; pending_count: number }>(
        `/api/v1/likes/incoming?${query}`
      );
      cards = reset ? page.cards : [...cards, ...page.cards];
      cursor = page.next_cursor;
    } catch (problem) {
      error = problem instanceof ApiError && problem.status === 409
        ? problem.message
        : problem instanceof Error ? problem.message : 'Likes are unavailable.';
    } finally {
      loading = false;
    }
  }

  async function react(targetID: string, action: 'like' | 'pass') {
    acting = targetID;
    error = '';
    try {
      const result = await apiJSON<{ outcome: ReactionOutcome; match_id?: string }>('/api/v1/reactions', {
        method: 'POST',
        body: JSON.stringify({ target_id: targetID, action, source: 'likes' })
      });
      cards = cards.filter((item) => item.player.player_id !== targetID);
      await refreshPendingLikes();
      if (!cards.length && cursor) await load(false);
      const presentation = reactionPresentation(result.outcome, 'likes');
      if (result.outcome === 'matched') noteMatchCreated();
      const next = cards[0]?.player;
      status = next ? `Next player: ${next.display_name}.` : 'Likes queue complete.';
      if (presentation) await reactionScene.play(presentation);
      await tick();
      if (next) document.getElementById(`name-${next.player_id}`)?.focus({ preventScroll: true });
      else heading?.focus({ preventScroll: true });
      if (!presentation) showToast(action === 'pass' ? 'Pass saved.' : 'Like saved.');
    } catch (problem) {
      if (problem instanceof ApiError && (problem.status === 404 || problem.status === 409 || problem.status === 410)) {
        await load(true);
      }
      await refreshPendingLikes();
      error = problem instanceof Error ? problem.message : 'That reaction did not save.';
    } finally {
      acting = '';
    }
  }

  async function afterSafety(targetID: string) {
    cards = cards.filter((item) => item.player.player_id !== targetID);
    await refreshPendingLikes();
    if (!cards.length && cursor) await load(false);
    const next = cards[0]?.player;
    status = next ? `Next player: ${next.display_name}.` : 'Likes queue complete.';
    await tick();
    if (next) document.getElementById(`name-${next.player_id}`)?.focus({ preventScroll: true });
    else heading?.focus({ preventScroll: true });
  }

  async function openSafety(cardItem: DiscoveryCard) {
    safetyTarget = cardItem;
    await tick();
    await safety.openReport();
  }
</script>

<svelte:head><title>Likes you · Tennis Connect</title></svelte:head>

<section class="page narrow stack">
  <header class="page-head">
    <div>
      <p class="kicker">They already said yes</p>
      <h1 tabindex="-1" bind:this={heading}>Likes you</h1>
      <p class="muted mb-0">Like back to match, or pass.</p>
    </div>
  </header>
  <p class="visually-hidden" role="status" aria-live="polite">{status}</p>
  {#if error}<p class="alert alert-danger" role="alert">{error}</p>{/if}
  {#if loading}
    <LoadingSkeleton variant="discover" />
  {:else if !card}
    <div class="sheet-card stack">
      <h2>No pending likes</h2>
      <p class="muted mb-0">New likes will appear here.</p>
      <a class="btn btn-primary align-self-start" href="/discover">Go to Discover</a>
    </div>
  {:else}
    <ClubCard
      player={card.player}
      profileHref={`/discover/${card.player.player_id}`}
      busy={acting === card.player.player_id || !$online}
      onlike={() => react(card.player.player_id, 'like')}
      onpass={() => react(card.player.player_id, 'pass')}
      onsafety={() => void openSafety(card)}
    />
    {#if cursor}
      <button class="btn btn-outline-secondary" disabled={loading} onclick={() => load(false)}>More likes</button>
    {/if}
  {/if}
  <ReactionScene bind:this={reactionScene} />
  <SafetyDialog
    bind:this={safety}
    targetId={safetyTarget?.player.player_id ?? ''}
    targetName={safetyTarget?.player.display_name ?? 'this player'}
    onBlocked={() => {
      if (safetyTarget) void afterSafety(safetyTarget.player.player_id);
    }}
    onReported={() => {
      if (safetyTarget) void afterSafety(safetyTarget.player.player_id);
    }}
  />
</section>
