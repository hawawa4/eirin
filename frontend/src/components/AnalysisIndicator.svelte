<script lang="ts">
  // Header pill shown while the library is being analyzed in the background.
  // Clicking it opens Settings, where it can be turned off.
  import {
    autoAnalysisState,
    describeAutoAnalysis,
    isWorking,
  } from "../lib/analysis/autoAnalysis.svelte";

  interface Props {
    onopen: () => void;
  }
  let { onopen }: Props = $props();

  let status = $derived(autoAnalysisState.status);
  let label = $derived(
    status?.phase === "locating"
      ? "Placing frames"
      : `Analyzing ${Math.min((status?.done ?? 0) + 1, status?.total ?? 0).toLocaleString()}/${(status?.total ?? 0).toLocaleString()}`,
  );
  let file = $derived(status?.current ? status.current.split(/[\\/]/).pop() : "");
</script>

{#if status && isWorking(status)}
  <button
    class="analysis-pill"
    title="{describeAutoAnalysis(status)}{file
      ? `: ${file}`
      : ''}. Eirin measures new frames in the background (stars, FWHM, position). Click for the setting."
    onclick={onopen}
  >
    <span class="spinner" aria-hidden="true"></span>
    <span class="label">{label}</span>
  </button>
{/if}

<style>
  .analysis-pill {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 4px 10px;
    border: 1px solid var(--border);
    border-radius: 14px;
    background: var(--bg-base);
    color: var(--text-secondary);
    font: inherit;
    font-size: var(--fs-sm);
    cursor: pointer;
    white-space: nowrap;
  }
  .analysis-pill:hover {
    background: var(--bg-row-hover);
    color: var(--text-primary);
  }
  .spinner {
    width: 9px;
    height: 9px;
    flex-shrink: 0;
    border: 2px solid var(--border);
    border-top-color: var(--text-secondary);
    border-radius: 50%;
    animation: spin 1.2s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
