<script lang="ts">
  import type { AvatarOption } from '#lib/identity';
  let { avatars, selected = $bindable('portrait-01') }: {
    avatars: AvatarOption[];
    selected?: string;
  } = $props();
</script>

<fieldset class="identity-picker">
  <legend>Portrait</legend>
  {#if avatars.length === 0}
    <p class="muted mb-0" role="status">Portraits are unavailable right now.</p>
  {:else}
    <div class="identity-grid">
      {#each avatars as avatar (avatar.id)}
        <label class="identity-option" class:selected={selected === avatar.id}>
          <input type="radio" name="avatar_id" value={avatar.id} bind:group={selected} />
          <img src={avatar.url} alt="" width="64" height="64" />
          <span>{avatar.label}</span>
        </label>
      {/each}
    </div>
  {/if}
</fieldset>

<style>
  .identity-picker { border: 0; padding: 0; margin: 0; min-width: 0; }
  legend { font-size: 0.9rem; font-weight: 700; margin-bottom: 0.4rem; }
  .identity-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(7rem, 1fr)); gap: 0.5rem; }
  .identity-option { display: grid; justify-items: center; gap: 0.25rem; min-height: var(--tap); padding: 0.5rem; border: 2px solid var(--line); border-radius: var(--radius-chip); text-align: center; cursor: pointer; }
  .identity-option.selected { border-color: var(--court-deep); outline: 2px solid var(--ball); outline-offset: 2px; }
  .identity-option input { position: absolute; opacity: 0; width: 1px; height: 1px; }
  .identity-option img { width: 4rem; height: 4rem; border-radius: var(--radius-chip); }
  .identity-option:focus-within { outline: 3px solid var(--sky); outline-offset: 2px; }
  .identity-option span { font-size: 0.78rem; line-height: 1.2; overflow-wrap: anywhere; }
</style>
