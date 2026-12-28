<script lang="ts">
  import type { RacquetOption, RacquetSelection } from '#lib/identity';
  let { racquets = [], selected = $bindable<RacquetSelection[]>([]) }: {
    racquets?: RacquetOption[];
    selected?: RacquetSelection[];
  } = $props();

  function toggle(id: string, checked: boolean) {
    if (checked) {
      if (selected.length >= 3) return;
      selected = [...selected, { racquet_id: id, preferred: false }];
    } else {
      selected = selected.filter((item) => item.racquet_id !== id);
    }
  }

  function prefer(id: string) {
    selected = selected.map((item) => ({ ...item, preferred: item.racquet_id === id }));
  }
</script>

<fieldset class="identity-picker">
  <legend>Racquets (up to 3)</legend>
  {#if racquets.length === 0}
    <p class="muted mb-0" role="status">Racquets are unavailable right now.</p>
  {/if}
  <div class="racquet-list">
    {#each racquets as racquet (racquet.id)}
      {@const chosen = selected.find((item) => item.racquet_id === racquet.id)}
      <div class="racquet-row" class:selected={chosen}>
        <label>
          <input type="checkbox" checked={Boolean(chosen)} disabled={!chosen && selected.length >= 3} onchange={(event) => toggle(racquet.id, event.currentTarget.checked)} />
          <img src={racquet.icon_url} alt="" width="36" height="36" />
          <span><strong>{racquet.brand}</strong> {racquet.model}</span>
        </label>
        {#if chosen}
          <label class="preferred">
            <input type="radio" name="preferred_racquet" checked={chosen.preferred} onchange={() => prefer(racquet.id)} />
            Preferred
          </label>
        {/if}
      </div>
    {/each}
  </div>
</fieldset>

<style>
  .identity-picker { border: 0; padding: 0; margin: 0; min-width: 0; }
  legend { font-size: 0.9rem; font-weight: 700; margin-bottom: 0.4rem; }
  .racquet-list { display: grid; gap: 0.4rem; }
  .racquet-row { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.5rem; padding: 0.5rem; border: 2px solid var(--line); border-radius: var(--radius-chip); }
  .racquet-row.selected { border-color: var(--court-deep); }
  .racquet-row > label:first-child { display: flex; align-items: center; gap: 0.5rem; min-height: var(--tap); flex: 1 1 10rem; }
  .racquet-row img { width: 2.2rem; height: 2.2rem; }
  .preferred { display: flex; align-items: center; gap: 0.3rem; min-height: var(--tap); }
  .racquet-row input[type='checkbox'],
  .preferred input[type='radio'] {
    flex: none;
    width: 1.25rem;
    height: 1.25rem;
    min-height: 1.25rem;
    padding: 0;
    accent-color: var(--court-deep);
  }
  input:focus-visible { outline: 3px solid var(--sky); outline-offset: 2px; }
</style>
