<script lang="ts">
import Icon from '#lib/Icon.svelte';
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { apiJSON, type Profile } from '#lib/api';
  import AreaEditor from '#lib/AreaEditor.svelte';
  import ProfileForm from '#lib/ProfileForm.svelte';

  let profile: Profile | null = null;
  let areaLabel = '';
  let step = 1;
  let ready = false;
  let loading = true;

  onMount(async () => {
    try {
      profile = await apiJSON<Profile>('/api/v1/profile');
      step = 2;
    } catch {
      profile = null;
    }
    loading = false;
    try {
      const location = await apiJSON<{ area_label: string }>('/api/v1/location');
      areaLabel = location.area_label;
    } catch {
      areaLabel = '';
    }
    ready = Boolean(profile && areaLabel);
  });

  async function finish() {
    await goto('/discover');
  }
</script>

<svelte:head>
  <title>Set up your player card · Tennis Connect</title>
</svelte:head>

<section class="page narrow stack">
  <header class="page-head">
    <div>
      <p class="kicker">Onboarding · {step} of 3</p>
      <h1>Build your player card</h1>
    </div>
  </header>

  <div class="onboarding-tracker">
    <div class="segmented" role="progressbar" aria-label="Onboarding progress" aria-valuenow={step} aria-valuemin="1" aria-valuemax="3">
      {#each [1, 2, 3] as marker}
        <span class="segment" class:on={step >= marker}></span>
      {/each}
    </div>
    <p class="muted mb-0">Only what another player needs to decide whether to play with you.</p>
  </div>

  {#if step === 1}
    <div class="sheet-card stack">
      <h2><Icon name="person" class="me-2" />Your profile</h2>
      {#if loading}
        <p role="status">Loading profile…</p>
      {:else}
        <ProfileForm
          initial={profile}
          submitLabel="Save and continue"
          onSaved={async () => {
            try {
              profile = await apiJSON<Profile>('/api/v1/profile');
            } catch {
              // Keep the previous value; the saved form already succeeded.
            }
            ready = Boolean(profile && areaLabel);
            step = 2;
          }}
        />
      {/if}
    </div>
  {:else if step === 2}
    <div class="sheet-card stack">
      <h2><Icon name="geo-alt" class="me-2" />Where you play</h2>
      <AreaEditor
        initialArea={areaLabel}
        onSaved={(label) => {
          areaLabel = label;
          step = 3;
        }}
      />
      <button
        class="btn btn-outline-secondary"
        type="button"
        onclick={() => {
          step = 3;
        }}>Skip for now</button
      >
    </div>
  {:else}
    <div class="sheet-card stack">
      <h2><Icon name="flag" class="me-2" />Ready check</h2>
      <ul class="checklist">
        <li><span>Profile and portrait</span><strong>{profile ? 'Saved' : 'Missing'}</strong></li>
        <li><span>Area</span><strong>{areaLabel || 'Not set'}</strong></li>
      </ul>
      <p class="notice">
        Discover needs your player card and an area. Preset portraits are always ready and no upload is required.
      </p>
      {#if ready}
        <button class="btn btn-primary" onclick={finish}>Go to Discover</button>
      {:else}
        <div class="d-flex flex-wrap gap-2">
          <button class="btn btn-outline-secondary" onclick={() => (step = 1)}>Review profile</button>
          <button class="btn btn-outline-secondary" onclick={() => (step = 2)}>Review area</button>
        </div>
      {/if}
    </div>
  {/if}
</section>

<style>
  .onboarding-tracker {
    display: grid;
    gap: 0.4rem;
  }

  .onboarding-tracker .segmented {
    height: 8px;
  }

  .checklist {
    display: grid;
    gap: 0;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .checklist li {
    display: flex;
    justify-content: space-between;
    gap: 1rem;
    padding-block: 0.55rem;
    border-bottom: 1px solid var(--line);
  }

  .checklist li:last-child {
    border-bottom: 0;
  }
</style>
