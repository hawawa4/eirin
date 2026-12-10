<script lang="ts">
  // Desktop: background analysis of the library's new frames.
  import { RunAutoAnalysisNow, SetAutoAnalysis } from "$app";
  import { toast } from "../../lib/toast.svelte";
  import { formatDate } from "../../lib/utils";
  import {
    autoAnalysisState,
    describeAutoAnalysis,
    syncAutoAnalysisStatus,
  } from "../../lib/analysis/autoAnalysis.svelte";

  let status = $derived(autoAnalysisState.status);

  async function toggle(e: Event) {
    const on = (e.currentTarget as HTMLInputElement).checked;
    try {
      await SetAutoAnalysis(on);
    } catch (err) {
      toast.error(`Couldn't change background analysis: ${String(err)}`);
    }
    await syncAutoAnalysisStatus();
  }

  async function runNow() {
    try {
      await RunAutoAnalysisNow();
    } catch (err) {
      toast.error(`Couldn't start the analysis: ${String(err)}`);
    }
  }
</script>

<section class="card">
  <h2 class="section-title">Background analysis</h2>
  <p class="section-desc">
    Eirin measures every new light frame with Siril on its own: stars, FWHM, background and where it
    points in the sky. Frame checks, the Stack queue and Coverage use these. It works through one
    frame at a time, newest nights first, at low priority, and pauses while you stack, index or
    analyze frames yourself. It starts after indexing or an import, and looks again every 30
    minutes.
  </p>

  <label class="toggle-row">
    <input type="checkbox" checked={status?.enabled ?? true} onchange={toggle} disabled={!status} />
    Analyze new frames in the background
  </label>

  {#if status?.enabled}
    <div class="info-row">
      <span class="info-label">Status</span>
      <span class="info-value" class:error={!!status.error && status.phase === "idle"}>
        {describeAutoAnalysis(status)}
        {#if status.phase === "idle" && status.lastRun}
          · checked {formatDate(status.lastRun)}
        {/if}
      </span>
      <button class="btn-ghost small" onclick={runNow} disabled={status.phase !== "idle"}>
        Check now
      </button>
    </div>
  {/if}
</section>

<style>
  .toggle-row {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    cursor: pointer;
  }
  .error {
    color: var(--danger);
  }
</style>
