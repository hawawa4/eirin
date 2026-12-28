<script lang="ts">
  // The stacking form's frame filters, each over a best-to-worst curve of the
  // frames it cuts. The frames are measured by Eirin's stacker the first time (about 20
  // a second from a NAS) and remembered; the graphs fill in as they come.
  import { onMount } from "svelte";
  import { Events } from "@wailsio/runtime";
  import type * as app from "$models/app";
  import { GetFrameStats, MeasureFrames } from "$app";
  import {
    applyFilters,
    METRICS,
    withWeightedFwhm,
    type FrameStatsProgress,
    type Metric,
  } from "../../lib/projects/frameStats";
  import { plural } from "../../lib/utils";
  import FilterCurve from "./FilterCurve.svelte";

  interface Props {
    opts: app.StackingOptions;
    projectFolder: string;
    /** Nightly projects: the nights to stack, each filtered on its own. */
    sessionKeys: string[];
    native: boolean;
  }
  let { opts = $bindable(), projectFolder, sessionKeys, native }: Props = $props();

  const FIELDS: Record<
    Metric,
    {
      label: string;
      hint: string;
      key: "filterRoundness" | "filterWfwhm" | "filterBackground" | "filterStarCount";
    }
  > = {
    roundness: {
      label: "Roundness",
      hint: "1 is a perfectly round star; lower means trailing or wind",
      key: "filterRoundness",
    },
    wfwhm: {
      label: "wFWHM",
      hint: "Star size, made worse for frames with few stars; lower is sharper",
      key: "filterWfwhm",
    },
    background: {
      label: "Background",
      hint: "Sky brightness (0–65,535); higher means clouds, moonlight or dawn",
      key: "filterBackground",
    },
    stars: {
      label: "Star count",
      hint: "Stars detected; fewer means clouds or haze",
      key: "filterStarCount",
    },
  };

  let stats = $state.raw<app.FrameStat[]>([]);
  let total = $state(0);
  let measuring = $state(false);
  let error = $state("");

  onMount(() => {
    let closed = false;
    let job: ReturnType<typeof MeasureFrames> | null = null;
    const off = Events.On("framestats:progress", (event) => {
      const p = event.data as FrameStatsProgress;
      if (measuring && p?.projectFolder === projectFolder) stats = [...stats, ...p.frames];
    });
    void (async () => {
      try {
        const known = await GetFrameStats(projectFolder, sessionKeys);
        if (closed) return;
        stats = known.measured;
        total = known.total;
        if (stats.length >= total) return;
        measuring = true;
        job = MeasureFrames(projectFolder, sessionKeys);
        const all = await job;
        if (!closed) stats = all.measured;
      } catch (e) {
        if (!closed) error = String(e);
      } finally {
        measuring = false;
      }
    })();
    return () => {
      closed = true;
      off();
      void job?.cancel();
    };
  });

  let frames = $derived(withWeightedFwhm(stats));
  let result = $derived(
    applyFilters(frames, {
      roundness: opts.filterRoundness,
      wfwhm: opts.filterWfwhm,
      background: opts.filterBackground,
      stars: opts.filterStarCount,
    }),
  );
  let left = $derived(frames.length - result.kept);
</script>

<div class="filters">
  {#each METRICS as m (m)}
    <FilterCurve
      metric={m}
      label={FIELDS[m].label}
      hint={FIELDS[m].hint}
      bind:pct={opts[FIELDS[m].key]}
      {frames}
      out={result.out[m]}
      cut={result.cut[m]}
    />
  {/each}
</div>

<div class="summary" role="status">
  {#if measuring}
    <progress max={total} value={stats.length}></progress>
    <span
      >Measuring frames, {stats.length.toLocaleString()} of {total.toLocaleString()}. No need to
      wait: you can stack now.</span
    >
  {:else if frames.length}
    <span class="total"
      >Keeps {result.kept.toLocaleString()} of {plural(frames.length, "frame")}{left
        ? `, leaves out ${left}`
        : ""}</span
    >
    {#if stats.length < total && !error}
      <span>{plural(total - stats.length, "frame")} couldn't be measured</span>
    {/if}
  {/if}
  {#if error}<span class="error">No graphs: {error}</span>{/if}
  {#if frames.length}
    <span class="legend"
      ><i class="kept"></i>kept <i class="out"></i>left out{sessionKeys.length > 1
        ? ", night by night"
        : ""}</span
    >
  {/if}
</div>
{#if !native && frames.length}
  <span class="note">Measured by Eirin's stacker. Siril's numbers differ a little.</span>
{/if}

<style>
  .filters {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px 24px;
  }
  .summary {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 12px;
    min-height: 1.4em;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    font-variant-numeric: tabular-nums;
  }
  .total {
    font-size: var(--fs-sm);
    color: var(--text-primary);
  }
  .legend {
    margin-left: auto;
  }
  .legend i {
    display: inline-block;
    width: 8px;
    height: 8px;
    margin: 0 4px 0 8px;
    border-radius: 2px;
  }
  .kept {
    background: var(--accent);
  }
  .out {
    background: var(--danger);
  }
  progress {
    appearance: none;
    -webkit-appearance: none;
    width: 120px;
    height: 4px;
    border: none;
    border-radius: 2px;
    background: var(--border);
    overflow: hidden;
  }
  progress::-webkit-progress-bar {
    background: var(--border);
  }
  progress::-webkit-progress-value {
    background: var(--accent);
  }
  .error {
    color: var(--warning, #d9a441);
    word-break: break-word;
  }
  .note {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
</style>
