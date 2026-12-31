<script lang="ts">
  // Every picture shown on the sky, the topmost first.
  import { onDestroy } from "svelte";
  import type * as app from "$models/app";

  interface Props {
    /** In z-order (last = top). */
    shown: app.AtlasIndexEntry[];
    onpick: (path: string) => void;
    onhide: (path: string) => void;
    onhideall: () => void;
    onpoint: (path: string | null) => void;
    onmenu: (e: MouseEvent, path: string) => void;
    /** The public gallery: no file names. */
    gallery?: boolean;
  }
  let { shown, onpick, onhide, onhideall, onpoint, onmenu, gallery = false }: Props = $props();

  // Gone with the pointer still on it: no leave event comes.
  onDestroy(() => onpoint(null));

  let stack = $derived([...shown].reverse());
</script>

<section>
  <div class="head">
    <h3>Shown ({shown.length})</h3>
    <button class="link" onclick={onhideall}>Hide all</button>
  </div>
  <ul onmouseleave={() => onpoint(null)}>
    {#each stack as f, i (f.nasPath)}
      <li onmouseenter={() => onpoint(f.nasPath)} oncontextmenu={(e) => onmenu(e, f.nasPath)}>
        <button
          class="name"
          onclick={() => onpick(f.nasPath)}
          title={i === 0 ? "On top" : "Bring to front"}
        >
          <span>{f.object || f.name}</span>
          {#if !gallery}<span class="file">{f.name}</span>{/if}
        </button>
        <button
          class="hide"
          onclick={() => {
            onpoint(null);
            onhide(f.nasPath);
          }}
          title="Hide"
          aria-label="Hide {f.object || f.name}">✕</button
        >
      </li>
    {/each}
  </ul>
</section>

<style>
  section {
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    margin-bottom: 4px;
  }
  h3 {
    margin: 0;
    font-size: var(--fs-xs);
    font-weight: 600;
    color: var(--text-secondary);
  }
  .link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
    font-size: var(--fs-xs);
    cursor: pointer;
  }
  .link:hover {
    text-decoration: underline;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  li {
    display: flex;
    align-items: stretch;
    border-radius: 4px;
  }
  li:hover {
    background: var(--bg-row-hover);
  }
  .name {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    background: none;
    border: none;
    padding: 3px 6px;
    cursor: pointer;
    color: var(--text-primary);
    font-size: var(--fs-sm);
    text-align: left;
  }
  .file {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hide {
    flex-shrink: 0;
    width: 26px;
    background: none;
    border: none;
    color: var(--text-secondary);
    cursor: pointer;
    font-size: var(--fs-xs);
  }
  .hide:hover {
    color: var(--danger);
  }
</style>
