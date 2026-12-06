<script lang="ts">
  // The project's frame check, as one line above its frames: progress while
  // Siril analyzes the lights, then either "N frames look bad — Review…" or
  // an all-clear. Nothing is shown for a project without lights.
  import type * as app from "$models/app";
  import { isChecking, summarizeIssues } from "../../lib/projects/check.svelte";
  import { plural } from "../../lib/utils";

  interface Props {
    check: app.ProjectCheck | null;
    /** The live progress (events), newer than check.progress. */
    progress: app.ProjectCheckProgress | null;
    sirilAvailable: boolean;
    onstart: () => void;
    oncancel: () => void;
    onreview: () => void;
  }
  let { check, progress, sirilAvailable, onstart, oncancel, onreview }: Props = $props();

  let running = $derived(isChecking(progress));
  let pct = $derived(
    progress && progress.total > 0 ? Math.round((progress.done / progress.total) * 100) : 0,
  );
  let suspects = $derived(check?.suspects ?? []);
  let pendingNote = $derived(
    check && check.pending > 0 ? `${plural(check.pending, "light")} not analyzed yet` : "",
  );
</script>

{#if check && check.lights > 0}
  {#if running && progress}
    <section class="check" aria-live="polite">
      <span class="spinner" aria-hidden="true"></span>
      <span class="title">Checking frames</span>
      <span class="dim">
        {#if progress.phase === "queued"}
          queued behind another project
        {:else if progress.phase === "waiting"}
          paused while the stack runs ({progress.done} of {progress.total} analyzed)
        {:else}
          Siril is analyzing {Math.min(progress.done + 1, progress.total)} of {progress.total}
        {/if}
      </span>
      {#if progress.total > 0}
        <div
          class="track"
          role="progressbar"
          aria-label="Frame check progress"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
        >
          <div class="fill" style="width: {pct}%"></div>
        </div>
      {/if}
      {#if suspects.length}
        <button class="btn-secondary small" onclick={onreview}
          >Review {plural(suspects.length, "bad frame")} so far…</button
        >
      {/if}
      <span class="spacer"></span>
      <button class="btn-ghost small" onclick={oncancel}>Stop</button>
    </section>
  {:else if suspects.length}
    <section class="check bad" role="status">
      <span class="icon" aria-hidden="true">⚠</span>
      <span class="title"
        >{plural(suspects.length, "frame")} look{suspects.length === 1 ? "s" : ""} bad</span
      >
      <span class="dim">{summarizeIssues(suspects)}</span>
      <span class="spacer"></span>
      {#if pendingNote && sirilAvailable}
        <button class="btn-ghost small" onclick={onstart} title="Analyze the rest with Siril"
          >{pendingNote}: analyze</button
        >
      {/if}
      <button class="btn-primary small" onclick={onreview}>Review…</button>
    </section>
  {:else if check.pending > 0}
    <section class="check">
      <span class="title">Frame check</span>
      <span class="dim">
        {plural(check.pending, "light")} of {check.lights} not analyzed yet{progress?.phase ===
        "failed"
          ? ` (last try failed: ${progress.error})`
          : ""}
      </span>
      <span class="spacer"></span>
      <span title={sirilAvailable ? "" : "Siril not found — configure it in Settings"}>
        <button
          class="btn-secondary small"
          disabled={!sirilAvailable}
          onclick={onstart}
          title="Measure each light with Siril and point out the bad ones">Check frames</button
        >
      </span>
    </section>
  {:else if check.analyzed > 0}
    <section class="check ok">
      <span class="icon" aria-hidden="true">✓</span>
      <span class="dim">
        Frame check: no bad frames among {plural(check.analyzed, "analyzed light")}{check.kept
          ? ` (${check.kept} kept on purpose)`
          : ""}
      </span>
    </section>
  {/if}
{/if}

<style>
  .check {
    margin: 12px 24px 0;
    padding: 8px 12px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--bg-panel);
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    font-size: var(--fs-sm);
  }
  .check.bad {
    border-color: var(--warning, #d9a441);
  }
  .check.ok {
    padding: 6px 12px;
  }
  .check.bad .icon {
    color: var(--warning, #d9a441);
  }
  .check.ok .icon {
    color: var(--success);
  }
  .title {
    font-weight: 600;
    color: var(--text-primary);
  }
  .dim {
    color: var(--text-secondary);
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: var(--fs-xs);
    padding: 3px 10px;
    margin-right: 0;
  }
  .track {
    width: 140px;
    height: 4px;
    border-radius: 2px;
    background: var(--bg-row-hover);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    background: var(--accent);
    transition: width 0.3s;
  }
  .spinner {
    width: 11px;
    height: 11px;
    border: 2px solid var(--border-accent);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
