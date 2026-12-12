<script lang="ts">
  // The Milky Way face-on, with the Sun, the targets in it, and the area the
  // view currently covers. Up is toward the Galactic Center's far side, the
  // Sun sits below the centre, as on most maps of the Galaxy.
  import { onMount } from "svelte";
  import type * as app from "$models/app";
  import type { Cloud } from "../../lib/universe/layers/disc";
  import { GC, dir, type Vec3 } from "../../lib/universe/coords";
  import { categoryCss } from "../../lib/universe/palette";
  import type { Theme } from "../../lib/types";

  interface Props {
    galaxy: Cloud;
    focus: Vec3;
    half: number;
    targets: readonly app.UniverseTarget[];
    theme: Theme;
  }

  let { galaxy, focus, half, targets, theme }: Props = $props();

  const SIZE = 150;
  /** Light years from the Galactic Center to the map's edge. */
  const EXTENT = 62_000;
  const S = SIZE / 2 / EXTENT;

  // Map: +X (toward the Galactic Center) is up, −Z (l = 90°) is right.
  const mx = (p: readonly number[]) => SIZE / 2 - (p[2] - GC[2]) * S;
  const my = (p: readonly number[]) => SIZE / 2 + (p[0] - GC[0]) * S;

  let canvas: HTMLCanvasElement;
  let backdrop: HTMLCanvasElement | null = null;
  const dpr = window.devicePixelRatio || 1;

  function drawBackdrop() {
    const c = document.createElement("canvas");
    c.width = c.height = SIZE * dpr;
    const g = c.getContext("2d");
    if (!g) return null;
    g.scale(dpr, dpr);
    g.globalCompositeOperation = "lighter";
    const red = theme === "red";
    for (let i = 0; i < galaxy.size.length; i += 2) {
      const p = [galaxy.pos[i * 3], galaxy.pos[i * 3 + 1], galaxy.pos[i * 3 + 2]];
      const r = galaxy.color[i * 3];
      const gg = galaxy.color[i * 3 + 1];
      const b = galaxy.color[i * 3 + 2];
      const l = 0.32 * r + 0.5 * gg + 0.18 * b;
      g.fillStyle = red
        ? `rgba(${Math.round(255 * l)}, ${Math.round(70 * l)}, ${Math.round(50 * l)}, 0.16)`
        : `rgba(${Math.round(255 * r)}, ${Math.round(255 * gg)}, ${Math.round(255 * b)}, 0.16)`;
      g.fillRect(mx(p) - 0.6, my(p) - 0.6, 1.2, 1.2);
    }
    return c;
  }

  function draw() {
    const g = canvas?.getContext("2d");
    if (!g) return;
    backdrop ??= drawBackdrop();
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, SIZE, SIZE);
    if (backdrop) g.drawImage(backdrop, 0, 0, SIZE, SIZE);

    for (const t of targets) {
      if (!(t.distanceLy > 0) || t.distanceLy > 150_000) continue;
      const p = dir(t.l, t.b).map((c) => c * t.distanceLy);
      g.fillStyle = categoryCss(t.category, theme);
      g.beginPath();
      g.arc(mx(p), my(p), 1.6, 0, Math.PI * 2);
      g.fill();
    }

    // The Sun.
    g.fillStyle = theme === "red" ? "#ffb08a" : "#fff3c0";
    g.beginPath();
    g.arc(mx([0, 0, 0]), my([0, 0, 0]), 2.4, 0, Math.PI * 2);
    g.fill();

    // The area in view.
    const r = Math.max(2, half * S);
    g.strokeStyle = theme === "red" ? "rgba(255,120,100,0.9)" : "rgba(200,220,255,0.9)";
    g.lineWidth = 1;
    g.strokeRect(mx(focus) - r, my(focus) - r, 2 * r, 2 * r);
  }

  onMount(() => draw());
  $effect(() => {
    void [focus, half, targets, theme];
    draw();
  });
  $effect(() => {
    void theme;
    backdrop = null;
    draw();
  });
</script>

<canvas
  bind:this={canvas}
  class="minimap"
  width={SIZE * dpr}
  height={SIZE * dpr}
  style:width="{SIZE}px"
  style:height="{SIZE}px"
  aria-label="Map of the Milky Way with the area in view"
></canvas>

<style>
  .minimap {
    display: block;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: rgba(0, 0, 0, 0.55);
  }
</style>
