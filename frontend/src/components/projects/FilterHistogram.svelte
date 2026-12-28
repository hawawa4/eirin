<script lang="ts">
  // One frame filter: its "keep the best N%" field over the spread of the
  // frames, with the ones it leaves out in the danger colour past the cut.
  import { formatMetric, histogram, type Metric } from "../../lib/projects/frameStats";
  import { plural } from "../../lib/utils";

  interface Props {
    metric: Metric;
    label: string;
    hint: string;
    pct: number;
    values: number[];
    out: boolean[];
    cut: number | null;
  }
  let { metric, label, hint, pct = $bindable(), values, out, cut }: Props = $props();

  const HEIGHT = 56;
  const GAP = 2;
  /** Bars are about this wide, gap included. */
  const PITCH = 9;

  let width = $state(0);
  let hovered = $state<number | null>(null);

  let hist = $derived(
    width > 0 ? histogram(values, out, cut, Math.max(8, Math.floor(width / PITCH))) : null,
  );
  let pitch = $derived(hist ? width / hist.bins.length : 0);
  let outCount = $derived(out.filter(Boolean).length);
  let cutX = $derived(hist && cut !== null ? ((cut - hist.lo) / (hist.hi - hist.lo)) * width : 0);

  /** Bar height; a single frame still shows. */
  function h(n: number): number {
    return hist && n > 0 ? Math.max(3, (n / hist.max) * (HEIGHT - 2)) : 0;
  }

  let caption = $derived.by(() => {
    if (!hist) return "";
    const b = hovered === null ? undefined : hist.bins[hovered];
    if (b) {
      const last = hovered === hist.bins.length - 1;
      const range =
        hovered === 0 && hist.below
          ? `up to ${formatMetric(metric, b.to)}`
          : last && hist.above
            ? `${formatMetric(metric, b.from)} and over`
            : `${formatMetric(metric, b.from)} – ${formatMetric(metric, b.to)}`;
      return `${range}: ${plural(b.kept + b.out, "frame")}${b.out ? `, ${b.out} left out` : ""}`;
    }
    if (!outCount) return "keeps every frame";
    return cut === null
      ? `${outCount} left out`
      : `${outCount} left out, cut at ${formatMetric(metric, cut)}`;
  });
</script>

<div class="filter">
  <label class="head" title={hint}>
    <span class="name">{label}</span>
    <span class="pct"
      ><input
        type="number"
        min="1"
        max="100"
        step="1"
        bind:value={pct}
        aria-label="{label}: keep"
      />
      %</span
    >
  </label>

  <div class="plot" bind:clientWidth={width} style:height="{HEIGHT}px">
    {#if hist}
      <svg {width} height={HEIGHT} role="img" aria-label="{label}: {caption}">
        {#each hist.bins as b, i (i)}
          {@const x = i * pitch + GAP / 2}
          {@const w = Math.max(1, pitch - GAP)}
          {@const kept = h(b.kept)}
          {@const lost = h(b.out)}
          <rect class="kept" {x} width={w} y={HEIGHT - kept} height={kept} rx="1" />
          <rect class="out" {x} width={w} y={HEIGHT - kept - lost} height={lost} rx="1" />
          <!-- The whole column answers the pointer, not just the bar. -->
          <rect
            class="hit"
            class:on={hovered === i}
            x={i * pitch}
            width={pitch}
            y="0"
            height={HEIGHT}
            role="presentation"
            onpointerenter={() => (hovered = i)}
            onpointerleave={() => (hovered = null)}
          />
        {/each}
        {#if cut !== null}
          <line class="cut" x1={cutX} x2={cutX} y1="0" y2={HEIGHT} />
        {/if}
      </svg>
    {/if}
  </div>

  <div class="axis">
    {#if hist}
      <span>{hist.below ? "≤ " : ""}{formatMetric(metric, hist.lo)}</span>
      <span class="caption">{caption}</span>
      <span>{hist.above ? "≥ " : ""}{formatMetric(metric, hist.hi)}</span>
    {/if}
  </div>
</div>

<style>
  .filter {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: var(--fs-sm);
    color: var(--text-primary);
  }
  .pct {
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .pct input {
    width: 58px;
    padding: 2px 4px 2px 6px;
    background: var(--bg-base);
    border: 1px solid var(--border);
    border-radius: 4px;
    color: var(--text-primary);
    font-size: var(--fs-sm);
    text-align: right;
    outline: none;
  }
  .pct input:focus {
    border-color: var(--accent);
  }
  .plot {
    border-bottom: 1px solid var(--border);
    overflow: hidden;
  }
  svg {
    display: block;
  }
  .kept {
    fill: var(--accent);
  }
  .out {
    fill: var(--danger);
  }
  .hit {
    fill: transparent;
  }
  .hit.on {
    fill: var(--text-primary);
    fill-opacity: 0.08;
  }
  .cut {
    stroke: var(--text-secondary);
    stroke-width: 1.5;
    stroke-dasharray: 6 4;
    pointer-events: none;
  }
  .axis {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    min-height: 1.4em;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .caption {
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
  }
</style>
