<script lang="ts">
  // The pictures at one spot of the sky, so any of them can be brought to the
  // front, however exactly they overlap. The order never changes, so the one
  // to click next stays put.
  import { onDestroy } from "svelte";
  import type * as app from "$models/app";
  import { previewUrl } from "../../lib/images";
  import { pictureFile } from "../../lib/pictures";
  import { formatDuration, telescopeLabel } from "../../lib/slideshow/frameInfo";
  import EyeButton from "./EyeButton.svelte";

  interface Props {
    pictures: app.AtlasIndexEntry[];
    selected: string;
    isShown: (path: string) => boolean;
    onpick: (path: string) => void;
    ontoggle: (path: string) => void;
    /** The picture under the pointer, to outline it on the sky. */
    onpoint: (path: string | null) => void;
    onmenu: (e: MouseEvent, path: string) => void;
    /** The public gallery: no file names. */
    gallery?: boolean;
  }
  let {
    pictures,
    selected,
    isShown,
    onpick,
    ontoggle,
    onpoint,
    onmenu,
    gallery = false,
  }: Props = $props();

  // Gone with the pointer still on it: no leave event comes.
  onDestroy(() => onpoint(null));

  /** Thumbnails are the export: the HQ switch is for the sky. */
  const thumb = (e: app.AtlasIndexEntry) =>
    previewUrl(pictureFile(e, false).path || e.nasPath, 512);

  function facts(e: app.AtlasIndexEntry): string {
    const scope = telescopeLabel(e.name, e.telescope);
    return [e.exposure > 0 ? formatDuration(e.exposure) : "", scope].filter(Boolean).join(" · ");
  }
</script>

<section>
  <h3 title="N: next one">{pictures.length} images here</h3>
  <ul onmouseleave={() => onpoint(null)}>
    {#each pictures as p (p.nasPath)}
      {@const shown = isShown(p.nasPath)}
      <li
        class:selected={p.nasPath === selected}
        class:hidden={!shown}
        onmouseenter={() => onpoint(p.nasPath)}
        oncontextmenu={(e) => onmenu(e, p.nasPath)}
      >
        <button
          class="pick"
          aria-current={p.nasPath === selected ? "true" : undefined}
          title={gallery ? "Bring to front" : `Bring to front: ${p.name}`}
          onclick={() => onpick(p.nasPath)}
        >
          <img src={thumb(p)} alt="" loading="lazy" decoding="async" />
          <span class="text">
            <span class="name">{p.object || p.name}</span>
            <span class="facts">{facts(p)}</span>
            {#if !gallery}<span class="facts file">{p.name}</span>{/if}
          </span>
        </button>
        <EyeButton {shown} name={p.object || p.name} onclick={() => ontoggle(p.nasPath)} />
      </li>
    {/each}
  </ul>
</section>

<style>
  h3 {
    margin: 0 0 4px;
    font-size: var(--fs-xs);
    font-weight: 600;
    color: var(--text-secondary);
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 260px;
    overflow-y: auto;
  }
  li {
    display: flex;
    align-items: center;
    border-radius: 4px;
    border-left: 3px solid transparent;
  }
  li:hover {
    background: var(--bg-row-hover);
  }
  li.selected {
    border-left-color: var(--accent);
    background: var(--bg-row);
  }
  li.hidden img {
    opacity: 0.4;
  }
  .pick {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px;
    background: none;
    border: none;
    color: var(--text-primary);
    text-align: left;
    cursor: pointer;
  }
  img {
    flex-shrink: 0;
    width: 56px;
    height: 42px;
    object-fit: cover;
    border-radius: 3px;
    background: var(--bg-row);
  }
  .text {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    font-size: var(--fs-sm);
  }
  .facts {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .name,
  .facts {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* Two versions often differ only at the end of their names. */
  .file {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    white-space: normal;
    word-break: break-all;
  }
</style>
