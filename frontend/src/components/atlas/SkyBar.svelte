<script lang="ts">
  // Top bar of the Sky Atlas and Coverage: where the view points (left), then
  // the view's own buttons, the sky layers and help (right).
  import type { Snippet } from "svelte";
  import type { SkyCamera } from "../../lib/atlas/camera.svelte";
  import { skyLayers } from "../../lib/atlas/skyLayers.svelte";
  import { ui } from "../../lib/uiState.svelte";
  import { formatDec, formatRA } from "../../lib/utils";
  import SkyButton from "./SkyButton.svelte";

  interface Props {
    cam: SkyCamera;
    /** Height (px) taken beyond the first row, for the panels under the bar. */
    extraHeight?: number;
    /** After the position: what is shown. */
    info: Snippet;
    /** Before the layer buttons. */
    actions: Snippet;
    /** After the layer buttons. */
    help: Snippet;
  }
  // eslint-disable-next-line no-useless-assignment -- bound: the parent reads it
  let { cam, extraHeight = $bindable(0), info, actions, help }: Props = $props();

  /** A bar up to this high (px) leaves the panels where they are. */
  const ONE_ROW = 30;
  let height = $state(0);
  $effect(() => {
    // 0 while the tab is hidden: keep the last real height.
    if (height > 0) extraHeight = Math.max(0, height - ONE_ROW);
  });

  let fovText = $derived(
    cam.fovDeg < 1
      ? `${(cam.fovDeg * 60).toFixed(1)}′`
      : `${cam.fovDeg.toFixed(cam.fovDeg < 10 ? 1 : 0)}°`,
  );
</script>

<div class="sky-bar" bind:clientHeight={height}>
  <div class="sky-hud">
    <span title="{cam.ra.toFixed(4)}°">RA {formatRA(cam.ra)}</span>
    <span title="{cam.dec.toFixed(4)}°">Dec {formatDec(cam.dec)}</span>
    <span>FOV {fovText}</span>
    <span class="hud-sep" aria-hidden="true"></span>
    {@render info()}
  </div>
  <div class="sky-controls">
    {@render actions()}
    <SkyButton
      active={skyLayers.showLabels}
      title={skyLayers.showLabels ? "Hide labels" : "Show labels"}
      onclick={() => (skyLayers.showLabels = !skyLayers.showLabels)}>Labels</SkyButton
    >
    <SkyButton
      active={ui.atlasConstellations}
      title={ui.atlasConstellations ? "Hide constellations" : "Show constellations"}
      onclick={() => (ui.atlasConstellations = !ui.atlasConstellations)}>Constellations</SkyButton
    >
    <SkyButton
      active={ui.atlasMilkyWay}
      title={ui.atlasMilkyWay ? "Hide the Milky Way" : "Show the Milky Way"}
      onclick={() => (ui.atlasMilkyWay = !ui.atlasMilkyWay)}>Milky Way</SkyButton
    >
    {@render help()}
  </div>
</div>

<style>
  .sky-bar {
    position: absolute;
    top: 8px;
    left: 10px;
    right: 10px;
    display: flex;
    align-items: flex-start;
    gap: 6px 12px;
    z-index: 40;
    /* The sky between the buttons stays draggable. */
    pointer-events: none;
  }
  .sky-hud,
  .sky-controls > :global(*) {
    pointer-events: auto;
  }
  .sky-hud {
    flex: none;
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 2px;
    font-size: var(--fs-xs);
    font-variant-numeric: tabular-nums;
    color: var(--text-primary);
    background: color-mix(in srgb, var(--bg-panel) 90%, transparent);
    padding: 4px 10px;
    border-radius: 5px;
    border: 1px solid var(--border);
    backdrop-filter: blur(2px);
    white-space: nowrap;
  }
  .hud-sep {
    width: 1px;
    align-self: stretch;
    background: var(--border-accent);
  }
  .sky-controls {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 6px 8px;
  }
  @media (max-width: 1000px) {
    .sky-controls {
      column-gap: 5px;
    }
  }
  @media (max-width: 700px) {
    .sky-bar {
      flex-wrap: wrap;
    }
    .sky-controls {
      flex-basis: 100%;
    }
  }
</style>
