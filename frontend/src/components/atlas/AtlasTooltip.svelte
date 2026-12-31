<script lang="ts">
  import type * as app from "$models/app";
  import { formatDuration, telescopeLabel } from "../../lib/slideshow/frameInfo";

  interface Props {
    /** The pictures under the pointer, topmost first. */
    entries: app.AtlasIndexEntry[];
    x: number;
    y: number;
    boundsW: number;
    boundsH: number;
  }

  let { entries, x, y, boundsW, boundsH }: Props = $props();

  const W = 260;
  const MAX = 5;
  let height = $state(0);
  let listed = $derived(entries.slice(0, MAX));
  let left = $derived(x + 16 + W > boundsW ? Math.max(4, x - 16 - W) : x + 16);
  let top = $derived(Math.max(4, Math.min(y - 10, boundsH - height - 4)));

  function facts(e: app.AtlasIndexEntry): string {
    const scope = telescopeLabel(e.name, e.telescope);
    return [e.exposure > 0 ? formatDuration(e.exposure) : "", scope].filter(Boolean).join(" · ");
  }
</script>

<div
  class="atlas-tooltip"
  style="left: {left}px; top: {top}px; width: {W}px;"
  bind:clientHeight={height}
>
  {#each listed as e (e.nasPath)}
    <div class="tt-row">
      <span class="tt-name">{e.object || e.name}</span>
      <span class="tt-facts">{facts(e)}</span>
    </div>
  {/each}
  {#if entries.length > MAX}
    <div class="tt-facts">+{entries.length - MAX} more</div>
  {/if}
</div>

<style>
  .atlas-tooltip {
    position: absolute;
    background: var(--bg-panel);
    border: 1px solid var(--border-accent);
    border-radius: 6px;
    padding: 7px 10px;
    pointer-events: none;
    z-index: 25;
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.4);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .tt-row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 10px;
  }
  .tt-name {
    min-width: 0;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tt-facts {
    flex-shrink: 0;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    font-variant-numeric: tabular-nums;
  }
</style>
