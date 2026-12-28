<script lang="ts">
  import { onMount } from 'svelte';
  import { apiJSON, type Profile, weekdayName } from '#lib/api';
  import { playWindows, type PlayWindow } from '#lib/dashboard';
  import AreaSheet from '#lib/AreaSheet.svelte';
  import LoadingSkeleton from '#lib/LoadingSkeleton.svelte';
  import Disclosure from '#lib/Disclosure.svelte';
  import PreviewDialog from '#lib/PreviewDialog.svelte';

  let profile: Profile | null = null;
  let area = '';
  let loading = true;
  let error = '';
  let areaSheet: { open: () => Promise<void> };
  let preview: { open: () => Promise<void> };

  const segments = [0, 1, 2, 3, 4, 5, 6, 7, 8, 9];

  let windows: { totalHours: number; windows: PlayWindow[] } = { totalHours: 0, windows: [] };
  let completed = 0;
  let completeness = 0;

  $: windows = playWindows(profile?.availability ?? []);
  $: checks = [
    Boolean(profile?.avatar_id),
    Boolean(profile?.bio.trim()),
    Boolean(profile?.availability.length),
    Boolean(area)
  ];
  $: completed = checks.filter(Boolean).length;
  $: completeness = Math.round((completed / checks.length) * 100);

  onMount(async () => {
    try {
      profile = await apiJSON<Profile>('/api/v1/profile');
    } catch (problem) {
      error = problem instanceof Error ? problem.message : 'Profile unavailable.';
    }
    try {
      area = (await apiJSON<{ area_label: string }>('/api/v1/location')).area_label;
    } catch {
      area = '';
    }
    loading = false;
  });

  function initials(name: string): string {
    return name
      .split(/\s+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((part) => part[0]?.toUpperCase() ?? '')
      .join('');
  }
</script>

<svelte:head>
  <title>You · Tennis Connect</title>
</svelte:head>

<section class="page profile-page stack">
  <header class="page-head">
    <div>
      <p class="kicker">Your card</p>
      <h1>You</h1>
      <p class="muted mb-0">The card other players see, and the one place to change it.</p>
    </div>
    <div class="page-actions">
      <a class="btn btn-outline-secondary" href="/profile/edit">Edit profile</a>
      <button class="btn btn-primary" type="button" onclick={() => preview.open()} disabled={!profile}>Preview as another player</button>
    </div>
  </header>

  {#if loading}
    <LoadingSkeleton variant="profile" />
  {:else if !profile}
    <div class="sheet-card stack">
      <p class="alert-box mb-0" role="alert">{error || 'Your profile is not complete.'}</p>
      <a class="btn btn-primary align-self-start" href="/onboarding">Finish onboarding</a>
    </div>
  {:else}
    <section class="kpi-strip" aria-label="Profile trackers">
      <article class="kpi">
        <h2 class="kpi-label">Profile complete</h2>
        <p class="kpi-value">{completeness}<span class="kpi-unit">%</span></p>
        <p class="kpi-delta">{completed} of {checks.length} checks</p>
        <div class="segmented" role="img" aria-label={`Profile ${completeness} percent complete`}>
          {#each segments as segment}
            <span class="segment" class:on={segment < Math.round(completeness / 10)}></span>
          {/each}
        </div>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Weekly play</h2>
        <p class="kpi-value">{windows.totalHours}<span class="kpi-unit">h</span></p>
        <p class="kpi-delta">{profile.availability.length} saved windows</p>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Portrait</h2>
        <p class="kpi-value">1</p>
        <p class="kpi-delta">{profile.avatar_label || 'Preset identity'}</p>
      </article>
      <article class="kpi">
        <h2 class="kpi-label">Area</h2>
        <p class="kpi-value small">{area ? 'Set' : 'Missing'}</p>
        <p class="kpi-delta">{area || 'Add a coarse area'}</p>
      </article>
    </section>

    {#if !profile.avatar_id}
      <div class="alert alert-warning" role="status">Choose a portrait before appearing in Discover.</div>
    {/if}

    <div class="profile-columns">
      <div class="profile-main stack">
        <article class="media-card">
          <div class="media-frame profile-portrait">
            <div class="media-fallback" aria-hidden="true">{initials(profile.display_name)}</div>
            {#if profile.avatar_url}
              <img src={profile.avatar_url} alt={`${profile.display_name}'s portrait`} onerror={(event) => ((event.currentTarget as HTMLImageElement).hidden = true)} />
            {/if}
            <span class="chip media-chip">{area || 'Area not set'}</span>
          </div>
          <div class="media-body">
            <div class="name-row">
              <h2 class="mb-0">{profile.display_name}{profile.age ? `, ${profile.age}` : ''}</h2>
              <span class="chip level">{profile.skill_level}</span>
            </div>
            <p class="muted mb-0 dotlist">
              <span>{profile.gender === 'woman' ? 'Woman' : 'Man'}</span>
              <span>interested in {profile.gender_preference}</span>
              <span>ages {profile.min_age}–{profile.max_age}</span>
            </p>
            {#if profile.bio}<p class="mb-0">{profile.bio}</p>{/if}
            <div class="page-actions">
              <a class="btn btn-primary" href="/discover">Go to Discover</a>
              <button class="btn btn-outline-secondary" type="button" onclick={() => areaSheet.open()}>Change area</button>
            </div>
          </div>
        </article>

        {#if profile.racquets?.length}
          <section class="sheet-card stack" aria-labelledby="profile-racquets-title">
            <h2 id="profile-racquets-title" class="mb-0">Racquets</h2>
            <ul class="plain-list">
              {#each profile.racquets as racquet}
                <li>{racquet.brand} {racquet.model}{racquet.preferred ? ' · preferred' : ''}</li>
              {/each}
            </ul>
          </section>
        {/if}
      </div>

      <div class="profile-side stack">
        <Disclosure label="Play times" level={2}>
          <ul class="plain-list">
            {#each profile.availability as slot}
              <li>{weekdayName(slot.weekday)}, {slot.start}–{slot.end}</li>
            {/each}
          </ul>
          <a class="disclosure-link" href="/profile/play-times">Edit play times</a>
        </Disclosure>

        <Disclosure label="Area" level={2}>
          <p>{area || 'No area set yet.'}</p>
          <button class="link-button" type="button" onclick={() => areaSheet.open()}>Change</button>
        </Disclosure>

        <section class="sheet-card stack" aria-labelledby="profile-settings-title">
          <div class="spread">
            <h2 id="profile-settings-title" class="mb-0">Settings</h2>
            <a href="/settings">Open</a>
          </div>
          <p class="muted mb-0">Matching, privacy, export and account controls.</p>
        </section>
      </div>
    </div>

    <AreaSheet bind:this={areaSheet} onSaved={(label) => (area = label)} />
    <PreviewDialog bind:this={preview} profile={profile} avatarUrl={profile.avatar_url ?? ''} {area} />
  {/if}
</section>

<style>
  .profile-page {
    width: min(100% - (2 * var(--space-page-x)), 46rem);
  }

  .profile-columns {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-stack);
    align-items: start;
  }

  .disclosure-link {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap);
    font-weight: 700;
  }

  @media (min-width: 992px) {
    .profile-page {
      width: min(100% - 2rem, 62rem);
    }

    .profile-columns {
      grid-template-columns: minmax(0, 1.05fr) minmax(0, 0.95fr);
      gap: 1rem;
    }
  }

  .level {
    text-transform: capitalize;
  }

  .link-button {
    display: inline-flex;
    align-items: center;
    justify-self: start;
    min-height: var(--tap);
    padding: 0;
    border: 0;
    border-radius: 0;
    background: transparent;
    color: var(--court);
    font: inherit;
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 0.18em;
  }

  .link-button:hover {
    background: transparent;
    color: var(--court-deep);
    transform: none;
    box-shadow: none;
  }
</style>
