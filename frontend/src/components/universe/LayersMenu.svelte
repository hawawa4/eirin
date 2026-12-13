<script lang="ts">
  import type { LayerToggles } from "../../lib/universe/layers/types";

  interface Props {
    layers: LayerToggles;
    onchange: (l: LayerToggles) => void;
  }

  let { layers, onchange }: Props = $props();
  let open = $state(false);
  let root: HTMLElement;

  const ITEMS: { key: keyof LayerToggles; label: string }[] = [
    { key: "photos", label: "Photo of the selected target" },
    { key: "labels", label: "Labels" },
    { key: "arrows", label: "Lines from the Sun" },
    { key: "milkyWay", label: "Milky Way" },
    { key: "constellations", label: "Constellations" },
    { key: "grid", label: "Grid, shells and rings" },
    { key: "celestial", label: "Celestial equator and pole" },
  ];

  function onwindowpointerdown(e: PointerEvent) {
    if (open && !root.contains(e.target as Node)) open = false;
  }
</script>

<svelte:window onpointerdown={onwindowpointerdown} />

<div class="layers" bind:this={root}>
  <button
    class="ctl-btn"
    class:active={open}
    aria-expanded={open}
    aria-haspopup="true"
    title="Choose what is drawn"
    onclick={() => (open = !open)}>Layers</button
  >
  {#if open}
    <div class="menu" role="group" aria-label="Layers">
      {#each ITEMS as it (it.key)}
        <label class="item">
          <input
            type="checkbox"
            checked={layers[it.key]}
            onchange={(e) => onchange({ ...layers, [it.key]: e.currentTarget.checked })}
          />
          {it.label}
        </label>
      {/each}
    </div>
  {/if}
</div>

<style>
  .layers {
    position: relative;
  }
  .menu {
    position: absolute;
    top: calc(100% + 6px);
    right: 0;
    min-width: 210px;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 6px;
    background: color-mix(in srgb, var(--bg-panel) 97%, transparent);
    border: 1px solid var(--border-accent);
    border-radius: 6px;
    box-shadow: 0 6px 24px rgba(0, 0, 0, 0.4);
    z-index: 50;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 6px;
    border-radius: 4px;
    font-size: var(--fs-md);
    color: var(--text-primary);
    cursor: pointer;
  }
  .item:hover {
    background: var(--bg-row-hover);
  }
</style>
