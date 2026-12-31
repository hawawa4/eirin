<script lang="ts">
  // The Milky Way face-on, with the Sun, the targets in it, and the area the
  // view currently covers, with an arrow the way the camera looks. Clicking the
  // map flies there. Seen from the galactic north, the Sun above the centre.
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
    /** Which way the camera looks (its yaw, radians). */
    yaw: number;
    targets: readonly app.UniverseTarget[];
    theme: Theme;
    /** Fly to a point in the galactic plane. */
    onfly: (p: Vec3) => void;
  }

  let { galaxy, focus, half, yaw, targets, theme, onfly }: Props = $props();

  const SIZE = 190;
  /** Light years from the Galactic Center to the map's edge. */
  const EXTENT = 62_000;
  const S = SIZE / 2 / EXTENT;

  // Map, seen from the galactic north: +X (away from the Sun) is down, −Z (l = 90°) is right.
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

    // The area in view, and where the camera looks.
    const r = Math.max(2, half * S);
    const color = theme === "red" ? "rgba(255,120,100,0.9)" : "rgba(200,220,255,0.9)";
    g.strokeStyle = g.fillStyle = color;
    g.lineWidth = 1;
    g.strokeRect(mx(focus) - r, my(focus) - r, 2 * r, 2 * r);
    g.save();
    g.translate(mx(focus), my(focus));
    // Yaw 0 looks along −Z, the map's right; it turns the same way on the map.
    g.rotate(-yaw);
    g.beginPath();
    g.moveTo(8, 0);
    g.lineTo(-4, 4.5);
    g.lineTo(-1.5, 0);
    g.lineTo(-4, -4.5);
    g.closePath();
    g.fill();
    g.restore();
  }

  function onclick(e: MouseEvent) {
    if (e.detail === 0) return; // from the keyboard: no place was picked
    const b = canvas.getBoundingClientRect();
    const px = ((e.clientX - b.left) / b.width) * SIZE;
    const py = ((e.clientY - b.top) / b.height) * SIZE;
    onfly([GC[0] + (py - SIZE / 2) / S, 0, GC[2] - (px - SIZE / 2) / S]);
  }

  onMount(() => draw());
  $effect(() => {
    void [focus, half, yaw, targets, theme];
    draw();
  });
  $effect(() => {
    void theme;
    backdrop = null;
    draw();
  });
</script>

<button
  class="map"
  type="button"
  title="Fly to a place in the Milky Way"
  aria-label="Map of the Milky Way with the area in view"
  {onclick}
>
  <canvas
    bind:this={canvas}
    class="minimap"
    width={SIZE * dpr}
    height={SIZE * dpr}
    style:width="{SIZE}px"
    style:height="{SIZE}px"
  ></canvas>
</button>

<style>
  .map {
    display: block;
    padding: 0;
    border: none;
    background: none;
    cursor: crosshair;
  }
  .minimap {
    display: block;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: rgba(0, 0, 0, 0.55);
  }
</style>
