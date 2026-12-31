<script lang="ts">
  import InfoTip from "../InfoTip.svelte";
  import ZoomStage from "../ZoomStage.svelte";
  // A target's pictures, full size over the 3-D view: fitted to the view at
  // first, then scroll to zoom, drag to pan, ←/→ through the target's
  // pictures, Esc to go back to where you were.
  import { onMount, untrack } from "svelte";
  import { fade } from "svelte/transition";
  import type * as app from "$models/app";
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

  let zoom = $state(1);
  let stage: ZoomStage;

  function step(d: number) {
    const i = index + d;
    if (i >= 0 && i < pictures.length) index = i;
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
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
        stage.zoomBy(1.5);
        break;
      case "-":
      case "_":
        stage.zoomBy(1 / 1.5);
        break;
      case "0":
        stage.reset();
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

  let date = $derived(pic.date ? pic.date.slice(0, 10) : "");
</script>

<svelte:window {onkeydown} />

<div
  class="pv"
  role="dialog"
  aria-modal="true"
  aria-label={`${title}: picture`}
  transition:fade={{ duration: 120 }}
>
  <div class="pv-stage">
    <ZoomStage
      bind:this={stage}
      bind:zoom
      path={file.path}
      picture={pic.path}
      alt={title}
      onbeside={onclose}
    >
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
    </ZoomStage>
  </div>

  <div class="pv-bar">
    <div class="pv-title">
      <strong>{title}</strong>
      {#if pictures.length > 1}<span class="pv-dim">{index + 1} / {pictures.length}</span>{/if}
      {#if date}<span class="pv-dim">{date}</span>{/if}
      {#if !gallery && pic.name}<span class="pv-dim pv-name" title={pic.name}>{pic.name}</span>{/if}
      {#if file.warning}<span class="pv-warn">{file.warning}</span>{/if}
    </div>
    <InfoTip text="Scroll or double-click to zoom, drag to pan, Esc to close." />
    {#if zoom > 1}
      <button class="pv-btn" onclick={() => stage.reset()} title="Fit (0)">Fit</button>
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
    flex: 1;
    min-height: 0;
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
</style>
