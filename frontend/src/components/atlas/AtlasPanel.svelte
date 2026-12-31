<script lang="ts">
  import InfoTip from "../InfoTip.svelte";
  import type * as app from "$models/app";
  import { formatDec, formatRA } from "../../lib/utils";
  import type { FrameSize } from "../../lib/atlas/footprint";
  import type { OrientationFix } from "../../lib/atlas/orientation";
  import { exposureText, formatDay, telescopeLabel } from "../../lib/slideshow/frameInfo";
  import { pictureFile } from "../../lib/pictures";
  import { ui } from "../../lib/uiState.svelte";
  import EyeButton from "./EyeButton.svelte";
  import ShownList from "./ShownList.svelte";
  import SpotPictures from "./SpotPictures.svelte";

  interface Props {
    /** The picture the details are of. */
    entry: app.AtlasIndexEntry;
    size: FrameSize | undefined;
    /** Every picture at the same spot of the sky, `entry` included. */
    here: app.AtlasIndexEntry[];
    /** All shown pictures, z-order (last = top). */
    shown: app.AtlasIndexEntry[];
    previewLoading: boolean;
    fix: OrientationFix;
    onclose: () => void;
    /** Shows a picture on top of the others, with its details. */
    onpick: (path: string) => void;
    /** Shows or hides a picture where it is. */
    ontoggle: (path: string) => void;
    onhideall: () => void;
    /** The picture pointed at, to outline it on the sky. */
    onpoint: (path: string | null) => void;
    onfixchange: (fix: OrientationFix) => void;
    onopen?: (nasPath: string) => void;
    /** Opens the Universe view on this picture's target. */
    onshowin3d?: (nasPath: string) => void;
    /** Right-click on the panel or a picture in it: the atlas's frame menu. */
    onmenu?: (nasPath: string, x: number, y: number) => void;
    /** The public gallery: no file names or frame type. */
    gallery?: boolean;
  }

  let {
    entry,
    size,
    here,
    shown,
    previewLoading,
    fix,
    onclose,
    onpick,
    ontoggle,
    onhideall,
    onpoint,
    onfixchange,
    onopen,
    onshowin3d,
    onmenu,
    gallery = false,
  }: Props = $props();

  function ctx(e: MouseEvent, path: string) {
    if (!onmenu) return;
    e.preventDefault();
    e.stopPropagation();
    onmenu(path, e.clientX, e.clientY);
  }

  let shownPaths = $derived(new Set(shown.map((e) => e.nasPath)));
  /** The list of everything shown says more than the pictures here. */
  let moreShown = $derived(
    shown.length > 1 && shown.some((e) => !here.some((h) => h.nasPath === e.nasPath)),
  );
  let exposure = $derived(exposureText(entry));
  let telescope = $derived(telescopeLabel(entry.name, entry.telescope));
  /** Which file of the picture is on screen, and a warning when there's no high quality one. */
  let shownFile = $derived(pictureFile(entry, ui.highQuality));
  let fixed = $derived(fix.offset !== 0 || fix.mirror);

  const OFFSETS: { value: number; label: string; title: string }[] = [
    { value: -90, label: "↺ 90°", title: "Rotate 90° counter-clockwise" },
    { value: 0, label: "0°", title: "No adjustment" },
    { value: 90, label: "↻ 90°", title: "Rotate 90° clockwise" },
    { value: 180, label: "180°", title: "Rotate 180°" },
  ];

  function fov(px: number): string {
    const deg = (px * entry.pixelScale) / 3600;
    return deg < 1 ? `${(deg * 60).toFixed(1)}′` : `${deg.toFixed(2)}°`;
  }
</script>

<aside
  class="atlas-panel"
  aria-label="Picture details"
  oncontextmenu={(e) => ctx(e, entry.nasPath)}
>
  <div class="ap-header">
    <div class="ap-title" title={entry.object || entry.name}>{entry.object || entry.name}</div>
    {#if here.length < 2}
      <EyeButton
        shown={shownPaths.has(entry.nasPath)}
        name={entry.object || entry.name}
        onclick={() => ontoggle(entry.nasPath)}
      />
    {/if}
    <button class="ap-close" onclick={onclose} title="Close (Esc)" aria-label="Close">✕</button>
  </div>

  <div class="ap-body">
    {#if here.length > 1}
      <SpotPictures
        pictures={here}
        selected={entry.nasPath}
        isShown={(p) => shownPaths.has(p)}
        {onpick}
        {ontoggle}
        {onpoint}
        onmenu={ctx}
        {gallery}
      />
    {/if}

    <dl class="ap-grid">
      {#if exposure}
        <dt>Exposure</dt>
        <dd>{exposure}</dd>
      {/if}
      {#if entry.date}
        <dt>Date</dt>
        <dd>{formatDay(entry.date)}</dd>
      {/if}
      {#if telescope}
        <dt>Telescope</dt>
        <dd>{telescope}</dd>
      {/if}
      {#if shownFile.warning}
        <dt>Quality</dt>
        <dd class="ap-warning">{shownFile.warning}</dd>
      {/if}
      {#if previewLoading}
        <dt>Preview</dt>
        <dd>loading…</dd>
      {/if}
      <dt>RA</dt>
      <dd title="{entry.ra.toFixed(5)}°">{formatRA(entry.ra)}</dd>
      <dt>Dec</dt>
      <dd title="{entry.dec.toFixed(5)}°">{formatDec(entry.dec)}</dd>
      <dt>Scale</dt>
      <dd>{entry.pixelScale.toFixed(2)} ″/px</dd>
      <dt>Rotation</dt>
      <dd>{entry.rotation.toFixed(1)}°</dd>
      {#if size}
        <dt>Size</dt>
        <dd>{size.width} × {size.height} px</dd>
        <dt>Field</dt>
        <dd>{fov(size.width)} × {fov(size.height)}</dd>
      {/if}
      {#if !gallery}
        <dt>File</dt>
        <dd class="ap-file" title={entry.nasPath}>{entry.name}</dd>
      {/if}
    </dl>

    {#if onopen}
      <button class="ap-open-btn" onclick={() => onopen(entry.nasPath)}>Open in Library →</button>
    {/if}
    {#if onshowin3d}
      <button class="ap-link ap-3d" onclick={() => onshowin3d(entry.nasPath)}>Show in 3-D →</button>
    {/if}

    {#if moreShown}
      <ShownList {shown} {onpick} onhide={ontoggle} {onhideall} {onpoint} onmenu={ctx} {gallery} />
    {/if}

    <details class="ap-fix">
      <summary
        >Fix orientation{fixed ? " (adjusted)" : ""}
        <InfoTip
          text="For a preview that doesn't line up with the stars around it. Lasts until Eirin closes."
        /></summary
      >
      <div class="ap-fix-btns" role="group" aria-label="Rotation adjustment">
        {#each OFFSETS as o (o.value)}
          <button
            class="fix-btn"
            class:active={fix.offset === o.value}
            aria-pressed={fix.offset === o.value}
            title={o.title}
            onclick={() => onfixchange({ ...fix, offset: o.value })}>{o.label}</button
          >
        {/each}
      </div>
      <label class="ap-fix-mirror">
        <input
          type="checkbox"
          checked={fix.mirror}
          onchange={(e) => onfixchange({ ...fix, mirror: e.currentTarget.checked })}
        />
        Invert rotation angle
      </label>
    </details>
  </div>
</aside>

<style>
  .atlas-panel {
    position: absolute;
    top: calc(48px + var(--controls-row, 0px));
    right: 10px;
    width: 290px;
    background: color-mix(in srgb, var(--bg-panel) 96%, transparent);
    border: 1px solid var(--border-accent);
    border-radius: 7px;
    z-index: 30;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    max-height: calc(100% - 184px - var(--controls-row, 0px));
    backdrop-filter: blur(4px);
    box-shadow: 0 6px 24px rgba(0, 0, 0, 0.4);
  }
  .ap-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px 8px 8px 12px;
    border-bottom: 1px solid var(--border);
    gap: 6px;
    flex-shrink: 0;
  }
  .ap-title {
    flex: 1;
    font-size: var(--fs-md);
    font-weight: 600;
    color: var(--text-primary);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ap-close {
    flex-shrink: 0;
    width: 26px;
    height: 26px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: none;
    border: 1px solid transparent;
    border-radius: 4px;
    color: var(--text-secondary);
    cursor: pointer;
    font-size: var(--fs-sm);
  }
  .ap-close:hover {
    color: var(--text-primary);
    border-color: var(--border);
    background: var(--bg-row-hover);
  }

  .ap-body {
    padding: 10px 12px 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    overflow-y: auto;
    min-height: 0;
  }
  .ap-grid {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 3px 10px;
    margin: 0;
    font-size: var(--fs-sm);
  }
  .ap-grid dt {
    color: var(--text-secondary);
  }
  .ap-grid dd {
    margin: 0;
    color: var(--text-primary);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .ap-warning {
    color: var(--warning, #d9a441);
  }
  .ap-file {
    font-size: var(--fs-xs);
    word-break: break-all;
    color: var(--text-secondary);
  }

  .ap-open-btn {
    padding: 7px 0;
    background: var(--accent);
    border: 1px solid var(--accent);
    border-radius: 5px;
    color: var(--accent-contrast);
    font-size: var(--fs-sm);
    font-weight: 600;
    cursor: pointer;
  }
  .ap-open-btn:hover {
    filter: brightness(1.1);
  }

  .ap-3d {
    align-self: flex-start;
    font-size: var(--fs-sm);
  }

  .ap-link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
    font-size: var(--fs-xs);
    cursor: pointer;
  }
  .ap-link:hover {
    text-decoration: underline;
  }
  .ap-fix {
    border-top: 1px solid var(--border);
    padding-top: 8px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .ap-fix summary {
    cursor: pointer;
    font-weight: 600;
  }
  .ap-fix summary:hover {
    color: var(--text-primary);
  }
  .ap-fix-btns {
    display: flex;
    gap: 4px;
  }
  .fix-btn {
    flex: 1;
    padding: 3px 0;
    font-size: var(--fs-xs);
    background: var(--bg-row);
    border: 1px solid var(--border);
    border-radius: 4px;
    color: var(--text-secondary);
    cursor: pointer;
  }
  .fix-btn:hover {
    border-color: var(--border-accent);
    color: var(--text-primary);
  }
  .fix-btn.active {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }
  .ap-fix-mirror {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-top: 6px;
    cursor: pointer;
  }
</style>
