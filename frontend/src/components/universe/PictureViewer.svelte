<script lang="ts">
  // A target's pictures, full size over the 3-D view: fitted to the view at
  // first, then scroll to zoom, drag to pan, ←/→ through the target's
  // pictures, Esc to go back to where you were.
  import { onMount, untrack } from "svelte";
  import { fade } from "svelte/transition";
  import type * as app from "$models/app";
  import { LEVELS, levelFor, levelRank, previewUrl } from "../../lib/images";
  import { hasBoth, pictureFile } from "../../lib/pictures";
  import { popModal, pushModal } from "../../lib/modalStack";
  import { ui } from "../../lib/uiState.svelte";

  interface Props {
    title: string;
    pictures: readonly app.UniversePicture[];
    /** The picture opened first. */
    start: number;
    /** The public gallery: no file names. */
    gallery?: boolean;
    onclose: () => void;
  }

  let { title, pictures, start, gallery = false, onclose }: Props = $props();

  // Only the starting picture: later changes of `start` don't move the viewer.
  let index = $state(untrack(() => Math.min(Math.max(start, 0), pictures.length - 1)));
  let pic = $derived(pictures[index]);
  let file = $derived(pictureFile(pic, ui.highQuality));

  const MARGIN = 16;
  const MAX_ZOOM = 16;
  let stageW = $state(0);
  let stageH = $state(0);
  /** Picture aspect (w/h), known once the placeholder or the picture has loaded. */
  let aspect = $state(1);
  let zoom = $state(1);
  let tx = $state(0);
  let ty = $state(0);

  /** The picture's box at zoom 1: as large as fits. */
  let fit = $derived.by(() => {
    const w = Math.max(stageW - 2 * MARGIN, 1);
    const h = Math.max(stageH - 2 * MARGIN, 1);
    return w / h > aspect ? { w: h * aspect, h } : { w, h: w / aspect };
  });

  /** Sharpest level asked for so far for this file (never steps down). */
  let level = $state<number>(LEVELS[0]);
  let loaded = $state(false);
  let failed = $state(false);
  $effect(() => {
    void file.path;
    loaded = false;
    failed = false;
    level = LEVELS[0];
  });
  $effect(() => {
    const want = levelFor(Math.max(fit.w, fit.h) * zoom);
    if (levelRank(want) > levelRank(level)) level = want;
  });

  // Fresh view for each picture.
  $effect(() => {
    void index;
    resetView();
  });

  function resetView() {
    zoom = 1;
    tx = 0;
    ty = 0;
  }

  /** Keeps the picture from being dragged out of the view. */
  function clampPan() {
    const mx = Math.max(0, (fit.w * zoom - stageW) / 2 + MARGIN * 4);
    const my = Math.max(0, (fit.h * zoom - stageH) / 2 + MARGIN * 4);
    tx = Math.min(mx, Math.max(-mx, tx));
    ty = Math.min(my, Math.max(-my, ty));
  }

  /** Zooms by `f` keeping the point under (x, y) (stage pixels) in place. */
  function zoomAt(f: number, x: number, y: number) {
    const z = Math.min(MAX_ZOOM, Math.max(1, zoom * f));
    const cx = x - stageW / 2;
    const cy = y - stageH / 2;
    tx = cx - ((cx - tx) * z) / zoom;
    ty = cy - ((cy - ty) * z) / zoom;
    zoom = z;
    if (z === 1) resetView();
    else clampPan();
  }

  let stage: HTMLElement;
  function local(e: { clientX: number; clientY: number }) {
    const r = stage.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  function onwheel(e: WheelEvent) {
    e.preventDefault();
    const px = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaMode === 2 ? e.deltaY * 400 : e.deltaY;
    const p = local(e);
    zoomAt(Math.exp(-px * 0.0025), p.x, p.y);
  }

  let drag: { x: number; y: number; moved: boolean } | null = null;
  function onpointerdown(e: PointerEvent) {
    if (e.button !== 0) return;
    if ((e.target as Element).closest(".pv-bar, .pv-step")) return;
    drag = { x: e.clientX, y: e.clientY, moved: false };
    stage.setPointerCapture(e.pointerId);
  }
  function onpointermove(e: PointerEvent) {
    if (!drag) return;
    const dx = e.clientX - drag.x;
    const dy = e.clientY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    drag.moved = true;
    drag.x = e.clientX;
    drag.y = e.clientY;
    if (zoom > 1) {
      tx += dx;
      ty += dy;
      clampPan();
    }
  }
  function onpointerup(e: PointerEvent) {
    const d = drag;
    drag = null;
    if (!d || d.moved) return;
    // A click beside the picture (at fit) goes back to the 3-D view.
    if (zoom === 1 && !(e.target as Element).closest(".pv-pic")) onclose();
  }
  function ondblclick(e: MouseEvent) {
    if (zoom > 1) resetView();
    else {
      const p = local(e);
      zoomAt(3, p.x, p.y);
    }
  }

  function step(d: number) {
    const i = index + d;
    if (i >= 0 && i < pictures.length) index = i;
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const c = { x: stageW / 2, y: stageH / 2 };
    switch (e.key) {
      case "Escape":
        onclose();
        break;
      case "ArrowLeft":
        step(-1);
        break;
      case "ArrowRight":
        step(1);
        break;
      case "+":
      case "=":
        zoomAt(1.5, c.x, c.y);
        break;
      case "-":
      case "_":
        zoomAt(1 / 1.5, c.x, c.y);
        break;
      case "0":
        resetView();
        break;
      case "q":
      case "Q":
        ui.highQuality = !ui.highQuality;
        break;
      default:
        return;
    }
    e.preventDefault();
    e.stopPropagation();
  }

  // Counts as a modal: the 3-D view's and the app's shortcuts stand down.
  let closeBtn: HTMLButtonElement;
  onMount(() => {
    const id = pushModal();
    const opener = document.activeElement;
    closeBtn.focus();
    return () => {
      popModal(id);
      if (opener instanceof HTMLElement) opener.focus();
    };
  });

  function onimgload(e: Event) {
    const im = e.currentTarget as HTMLImageElement;
    if (im.naturalWidth > 0 && im.naturalHeight > 0) aspect = im.naturalWidth / im.naturalHeight;
  }

  let date = $derived(pic.date ? pic.date.slice(0, 10) : "");
  let boxStyle = $derived(
    `width:${fit.w}px;height:${fit.h}px;transform:translate(${tx}px, ${ty}px) scale(${zoom})`,
  );
</script>

<svelte:window {onkeydown} />

<div
  class="pv"
  role="dialog"
  aria-modal="true"
  aria-label={`${title}: picture`}
  transition:fade={{ duration: 120 }}
>
  <div
    class="pv-stage"
    class:zoomed={zoom > 1}
    bind:this={stage}
    bind:clientWidth={stageW}
    bind:clientHeight={stageH}
    {onwheel}
    {onpointerdown}
    {onpointermove}
    {onpointerup}
    onpointercancel={() => (drag = null)}
    {ondblclick}
    role="presentation"
  >
    <div class="pv-pic" style={boxStyle}>
      <!-- The small level (usually cached from the 3-D view) until the sharp one is in. -->
      <img
        class="pv-thumb"
        src={previewUrl(file.path, LEVELS[0], 0)}
        alt=""
        draggable="false"
        onload={onimgload}
      />
      {#key file.path + level}
        <img
          class="pv-full"
          class:loaded
          src={previewUrl(file.path, level, 0)}
          alt={title}
          draggable="false"
          onload={(e) => {
            onimgload(e);
            loaded = true;
          }}
          onerror={() => (failed = true)}
        />
      {/key}
    </div>
    {#if failed}
      <p class="pv-msg">This picture couldn't be loaded.</p>
    {/if}

    {#if pictures.length > 1}
      <button
        class="pv-step prev"
        onclick={() => step(-1)}
        disabled={index === 0}
        title="Previous (←)">‹</button
      >
      <button
        class="pv-step next"
        onclick={() => step(1)}
        disabled={index === pictures.length - 1}
        title="Next (→)">›</button
      >
    {/if}
  </div>

  <div class="pv-bar">
    <div class="pv-title">
      <strong>{title}</strong>
      {#if pictures.length > 1}<span class="pv-dim">{index + 1} / {pictures.length}</span>{/if}
      {#if date}<span class="pv-dim">{date}</span>{/if}
      {#if !gallery && pic.name}<span class="pv-dim pv-name" title={pic.name}>{pic.name}</span>{/if}
      {#if file.warning}<span class="pv-warn">{file.warning}</span>{/if}
    </div>
    <span class="pv-hint">Scroll to zoom · drag to pan · double-click · Esc to close</span>
    {#if zoom > 1}
      <button class="pv-btn" onclick={resetView} title="Fit (0)">Fit</button>
    {/if}
    {#if hasBoth(pic)}
      <button
        class="pv-btn"
        class:active={ui.highQuality}
        onclick={() => (ui.highQuality = !ui.highQuality)}
        title="High quality: the processed FITS (Q)">HQ</button
      >
    {/if}
    <button class="pv-btn" bind:this={closeBtn} onclick={onclose} title="Back to 3-D (Esc)"
      >✕ Close</button
    >
  </div>
</div>

<style>
  .pv {
    position: absolute;
    inset: 0;
    z-index: 60;
    display: flex;
    flex-direction: column;
    background: rgba(2, 3, 8, 0.985);
    cursor: default;
  }
  .pv-stage {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: hidden;
    display: flex;
    align-items: center;
    justify-content: center;
    touch-action: none;
    cursor: zoom-in;
  }
  .pv-stage.zoomed {
    cursor: grab;
  }
  .pv-stage.zoomed:active {
    cursor: grabbing;
  }
  .pv-pic {
    position: relative;
    flex: none;
    transform-origin: center;
    box-shadow: 0 8px 40px rgba(0, 0, 0, 0.6);
  }
  .pv-pic img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    display: block;
    user-select: none;
  }
  .pv-thumb {
    filter: blur(6px);
  }
  .pv-full {
    opacity: 0;
    transition: opacity 0.2s;
  }
  .pv-full.loaded {
    opacity: 1;
  }
  .pv-msg {
    position: absolute;
    font-size: var(--fs-md);
    color: var(--text-secondary);
  }
  .pv-step {
    position: absolute;
    top: 50%;
    transform: translateY(-50%);
    width: 48px;
    height: 72px;
    font-size: 36px;
    line-height: 1;
    color: var(--text-primary);
    background: color-mix(in srgb, var(--bg-panel) 70%, transparent);
    border: 1px solid var(--border);
    border-radius: 8px;
    cursor: pointer;
  }
  .pv-step:disabled {
    opacity: 0.25;
    cursor: default;
  }
  .pv-step.prev {
    left: 16px;
  }
  .pv-step.next {
    right: 16px;
  }
  .pv-bar {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 10px 16px;
    font-size: var(--fs-md);
    color: var(--text-primary);
    background: color-mix(in srgb, var(--bg-panel) 92%, transparent);
    border-top: 1px solid var(--border);
  }
  .pv-title {
    display: flex;
    align-items: baseline;
    gap: 12px;
    min-width: 0;
    flex: 1;
  }
  .pv-title strong {
    font-size: var(--fs-lg);
  }
  .pv-dim {
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .pv-name {
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .pv-warn {
    color: var(--warning, #e0b050);
    white-space: nowrap;
  }
  .pv-hint {
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .pv-btn {
    padding: 6px 14px;
    font-size: var(--fs-md);
    font-weight: 600;
    color: var(--text-secondary);
    background: var(--bg-panel);
    border: 1px solid var(--border);
    border-radius: 5px;
    cursor: pointer;
  }
  .pv-btn:hover:not(.active) {
    color: var(--text-primary);
    border-color: var(--accent);
  }
  .pv-btn.active {
    color: var(--accent-contrast);
    background: var(--accent);
    border-color: var(--accent);
  }
  @media (max-width: 900px) {
    .pv-hint {
      display: none;
    }
  }
</style>
