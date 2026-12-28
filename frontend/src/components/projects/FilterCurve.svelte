<script lang="ts">
  // One frame filter: its "keep the best N%" field over a curve of the frames
  // from best to worst. The horizontal axis is the field's own percentage, so
  // the cut sits at N% and the frames past it are the ones left out. Better is
  // always higher: every curve falls to the right.
  import {
    formatMetric,
    goodness,
    rank,
    valueAt,
    type MeasuredFrame,
    type Metric,
    type RankedSet,
  } from "../../lib/projects/frameStats";

  interface Props {
    metric: Metric;
    label: string;
    hint: string;
    pct: number;
    frames: MeasuredFrame[];
    out: boolean[];
    cut: number | null;
  }
  let { metric, label, hint, pct = $bindable(), frames, out, cut }: Props = $props();

  const HEIGHT = 56;
  /** Keeps the line's own thickness inside the plot. */
  const PAD = 3;

  let width = $state(0);
  /** Pointer position, 0–1 along the axis. */
  let hovered = $state<number | null>(null);

  let ranking = $derived(rank(frames, metric, out, cut));
  let outCount = $derived(out.filter(Boolean).length);
  let cutX = $derived((ranking?.kept ?? 1) * width);

  /** The curve through frames `from`..`to` of a set, reaching both edges. */
  function points(set: RankedSet, from: number, to: number): string {
    const r = ranking;
    if (!r || to <= from) return "";
    const n = set.values.length;
    const at = (x: number, v: number) => {
      const y = HEIGHT - PAD - goodness(r, metric, v) * (HEIGHT - 2 * PAD);
      return `${(x * width).toFixed(1)},${y.toFixed(1)}`;
    };
    const pts = set.values.slice(from, to).map((v, i) => at((from + i + 0.5) / n, v));
    if (from === 0) pts.unshift(at(0, set.values[0]));
    if (to === n) pts.push(at(1, set.values[n - 1]));
    return pts.join(" ");
  }

  let caption = $derived.by(() => {
    if (!ranking) return "";
    if (hovered !== null) {
      const share = hovered;
      const at = ranking.sets.map((s) => valueAt(s, share));
      const from = formatMetric(metric, Math.min(...at));
      const to = formatMetric(metric, Math.max(...at));
      return `at ${Math.round(share * 100)}%: ${from === to ? from : `${from} – ${to}`}`;
    }
    if (!outCount) return "keeps every frame";
    return cut === null
      ? `${outCount} left out`
      : `${outCount} left out, cut at ${formatMetric(metric, cut)}`;
  });

  function onmove(e: PointerEvent) {
    if (width > 0) hovered = Math.min(1, Math.max(0, e.offsetX / width));
  }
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
    {#if ranking && width > 0}
      <svg
        {width}
        height={HEIGHT}
        role="img"
        aria-label="{label}, frames from best to worst: {caption}"
        class:many={ranking.sets.length > 1}
        onpointermove={onmove}
        onpointerleave={() => (hovered = null)}
      >
        {#if outCount}
          <rect class="out-area" x={cutX} y="0" width={Math.max(0, width - cutX)} height={HEIGHT} />
        {/if}
        {#each ranking.sets as s, i (i)}
          <polyline class="kept" points={points(s, 0, s.kept)} />
          {#if s.kept < s.values.length}
            <polyline class="out" points={points(s, Math.max(0, s.kept - 1), s.values.length)} />
          {/if}
        {/each}
        {#if outCount}
          <line class="cut" x1={cutX} x2={cutX} y1="0" y2={HEIGHT} />
        {/if}
        {#if hovered !== null}
          <line class="cursor" x1={hovered * width} x2={hovered * width} y1="0" y2={HEIGHT} />
        {/if}
      </svg>
    {/if}
  </div>

  <div class="axis">
    {#if ranking}
      <span>0% best</span>
      <span class="caption">{caption}</span>
      <span>worst 100%</span>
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
  polyline {
    fill: none;
    stroke-width: 2;
    stroke-linejoin: round;
  }
  .many polyline {
    stroke-width: 1.25;
    stroke-opacity: 0.75;
  }
  .kept {
    stroke: var(--accent);
  }
  .out {
    stroke: var(--danger);
  }
  .out-area {
    fill: var(--danger);
    fill-opacity: 0.16;
  }
  .cut {
    stroke: var(--text-secondary);
    stroke-width: 1.5;
    stroke-dasharray: 6 4;
  }
  .cursor {
    stroke: var(--text-primary);
    stroke-opacity: 0.5;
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
