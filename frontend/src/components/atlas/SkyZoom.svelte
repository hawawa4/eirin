<script lang="ts">
  // Zoom buttons of the Sky Atlas and Coverage, bottom-right.
  import type { SkyCamera } from "../../lib/atlas/camera.svelte";

  interface Props {
    cam: SkyCamera;
    onfit: () => void;
    fitLabel: string;
  }
  let { cam, onfit, fitLabel }: Props = $props();
</script>

<div class="sky-zoom" role="group" aria-label="Zoom">
  <button title="Zoom in (+)" aria-label="Zoom in" onclick={() => cam.zoomBy(1.4)}>+</button>
  <button title="Zoom out (−)" aria-label="Zoom out" onclick={() => cam.zoomBy(1 / 1.4)}>−</button>
  <button title="{fitLabel} (0)" aria-label={fitLabel} onclick={onfit}>⤢</button>
</div>

<style>
  .sky-zoom {
    position: absolute;
    bottom: 16px;
    right: 10px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    z-index: 20;
  }
  button {
    width: 32px;
    height: 32px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: color-mix(in srgb, var(--bg-panel) 92%, transparent);
    border: 1px solid var(--border);
    border-radius: 5px;
    color: var(--text-primary);
    font-size: var(--fs-lg);
    line-height: 1;
    cursor: pointer;
    backdrop-filter: blur(2px);
  }
  button:hover {
    color: var(--accent);
    border-color: var(--accent);
  }
</style>
