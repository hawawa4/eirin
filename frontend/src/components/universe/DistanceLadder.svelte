<script lang="ts">
  // A logarithmic strip of distances from 10 ly to a billion: regions, a dot
  // per target (stacked in lanes when close), and a cursor at the size of the
  // current view. Clicking or dragging on it zooms there; clicking a dot flies
  // to that target.
  import type * as app from "$models/app";
  import { formatLy } from "../../lib/universe/coords";
  import { categoryCss } from "../../lib/universe/palette";
  import { MIN_TRUE_HALF } from "../../lib/universe/zoom";
  import type { Theme } from "../../lib/types";

  interface Props {
    targets: readonly app.UniverseTarget[];
    /** Half-height of the view, light years. */
    half: number;
    /** Unfold fraction: the cursor only means something at true scale. */
    t: number;
    theme: Theme;
    selected: string | null;
    onzoom: (half: number) => void;
    onpick: (key: string) => void;
  }

  let { targets, half, t, theme, selected, onzoom, onpick }: Props = $props();

  const LO = 1; // log10(10 ly)
  const HI = 9; // log10(1 Gly)
  const PAD = 14;
  const LANE = 9;
  const MAX_LANES = 3;

  const REGIONS = [
    { from: 1, to: 3.5, label: "Neighbourhood" },
    { from: 3.5, to: 5.2, label: "Milky Way" },
    { from: 5.2, to: 6.7, label: "Local Group" },
    { from: 6.7, to: 9, label: "Deep sky" },
  ];

  let width = $state(600);
  const x = (lg: number) => PAD + ((lg - LO) / (HI - LO)) * (width - 2 * PAD);
  const lgAt = (px: number) => LO + ((px - PAD) / (width - 2 * PAD)) * (HI - LO);

  let dots = $derived.by(() => {
    const known = targets
      .filter((tg) => tg.distanceLy > 0)
      .map((tg) => ({ tg, x: x(Math.max(LO, Math.min(HI, Math.log10(tg.distanceLy)))) }))
      .sort((a, b) => a.x - b.x);
    const laneEnd: number[] = [];
    return known.map((d) => {
      let lane = laneEnd.findIndex((end) => d.x - end >= 10);
      if (lane < 0)
        lane = laneEnd.length < MAX_LANES ? laneEnd.length : laneEnd.indexOf(Math.min(...laneEnd));
      laneEnd[lane] = d.x;
      return { ...d, lane };
    });
  });

  let cursorX = $derived(x(Math.max(LO, Math.min(HI, Math.log10(Math.max(half, 1))))));
  let trueScale = $derived(t > 0.5);

  let svg: SVGSVGElement;
  let dragging = false;

  function zoomAt(clientX: number) {
    const r = svg.getBoundingClientRect();
    const lg = lgAt(clientX - r.left);
    onzoom(Math.max(MIN_TRUE_HALF, 10 ** Math.max(LO, Math.min(HI, lg))));
  }

  function onpointerdown(e: PointerEvent) {
    if ((e.target as Element).closest("[data-key]")) return;
    dragging = true;
    svg.setPointerCapture(e.pointerId);
    zoomAt(e.clientX);
  }
</script>

<div class="ladder" bind:clientWidth={width}>
  <svg
    bind:this={svg}
    {width}
    height="70"
    role="slider"
    tabindex="-1"
    aria-label="View size"
    aria-valuemin={10}
    aria-valuemax={1e9}
    aria-valuenow={Math.round(half)}
    aria-valuetext={formatLy(half)}
    {onpointerdown}
    onpointermove={(e) => dragging && zoomAt(e.clientX)}
    onpointerup={() => (dragging = false)}
    onpointercancel={() => (dragging = false)}
  >
    {#each REGIONS as r, i (r.label)}
      <rect
        class="region"
        class:alt={i % 2 === 1}
        x={x(r.from)}
        y="24"
        width={x(r.to) - x(r.from)}
        height="44"
      />
      <text class="region-label" x={x(r.from) + 6} y="65">{r.label}</text>
    {/each}
    {#each [1, 2, 3, 4, 5, 6, 7, 8, 9] as e (e)}
      <line class="tick" x1={x(e)} x2={x(e)} y1="20" y2="25" />
      <text class="tick-label" x={x(e)} y="15" text-anchor="middle"
        >{formatLy(10 ** e).replace(" ", " ")}</text
      >
    {/each}
    {#each dots as d (d.tg.key)}
      <circle
        class="dot"
        class:selected={d.tg.key === selected}
        data-key={d.tg.key}
        cx={d.x}
        cy={32 + d.lane * LANE}
        r={d.tg.key === selected ? 5.5 : 4}
        fill={categoryCss(d.tg.category, theme)}
        role="button"
        tabindex="-1"
        aria-label={`Fly to ${d.tg.name}`}
        onclick={() => onpick(d.tg.key)}
        onkeydown={(e) => e.key === "Enter" && onpick(d.tg.key)}
      >
        <title>{d.tg.name} · {formatLy(d.tg.distanceLy)}</title>
      </circle>
    {/each}
    <g class="cursor" class:dim={!trueScale}>
      <line x1={cursorX} x2={cursorX} y1="20" y2="68" />
      <polygon points="{cursorX - 6},20 {cursorX + 6},20 {cursorX},27" />
    </g>
  </svg>
</div>

<style>
  .ladder {
    width: 100%;
    user-select: none;
  }
  svg {
    display: block;
    cursor: ew-resize;
    touch-action: none;
  }
  .region {
    fill: color-mix(in srgb, var(--accent) 7%, transparent);
  }
  .region.alt {
    fill: color-mix(in srgb, var(--accent) 13%, transparent);
  }
  .region-label {
    font-size: var(--fs-sm);
    fill: var(--text-secondary);
    opacity: 0.8;
    pointer-events: none;
  }
  .tick {
    stroke: var(--text-secondary);
    opacity: 0.6;
  }
  .tick-label {
    font-size: var(--fs-sm);
    fill: var(--text-secondary);
    pointer-events: none;
  }
  .dot {
    cursor: pointer;
    stroke: rgba(0, 0, 0, 0.6);
    stroke-width: 1;
  }
  .dot.selected {
    stroke: var(--text-primary);
    stroke-width: 1.8;
  }
  .cursor line {
    stroke: var(--text-primary);
    stroke-width: 2;
  }
  .cursor polygon {
    fill: var(--text-primary);
  }
  .cursor.dim {
    opacity: 0.3;
  }
</style>
