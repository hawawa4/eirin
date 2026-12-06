<script lang="ts">
  // Header pill naming the project being stacked (there is one stacking job
  // at a time), from any tab. Clicking it opens the project and its progress.
  // A finished job stays until it is dismissed, here or in the project.
  import { stackingState } from "../lib/projects/stacking.svelte";

  interface Props {
    /** Opens the project (Projects tab). */
    onopen: (projectId: number) => void;
  }
  let { onopen }: Props = $props();

  let status = $derived(stackingState.status);
  let running = $derived(status?.phase === "running");
  let visible = $derived(
    !!status && status.phase !== "idle" && (running || !stackingState.dismissed),
  );
  let name = $derived(status?.projectName || "project");

  let label = $derived.by(() => {
    if (!status) return "";
    switch (status.phase) {
      case "running":
        if (status.kind === "nights" && status.sessionCount > 0)
          return `Stacking ${name} · night ${Math.min(status.sessionIndex + 1, status.sessionCount)}/${status.sessionCount}`;
        return `Stacking ${name}`;
      case "done":
        return `${name}: stacked`;
      case "cancelled":
        return `${name}: stack cancelled`;
      default:
        return `${name}: stack failed`;
    }
  });

  let hint = $derived(
    running && status?.step
      ? `${status.step} — click to see the progress`
      : "Open the project to see the stack",
  );
</script>

{#if visible && status}
  <div class="stack-pill" class:failed={status.phase === "failed"} class:done={!running}>
    <button
      class="open"
      title={hint}
      onclick={() => status.projectId && onopen(status.projectId)}
      disabled={!status.projectId}
    >
      {#if running}
        <span class="spinner" aria-hidden="true"></span>
      {:else if status.phase === "done"}
        <span class="icon ok" aria-hidden="true">✓</span>
      {:else}
        <span class="icon bad" aria-hidden="true">!</span>
      {/if}
      <span class="label">{label}</span>
    </button>
    {#if !running}
      <button
        class="dismiss"
        title="Dismiss"
        aria-label="Dismiss"
        onclick={() => (stackingState.dismissed = true)}>✕</button
      >
    {/if}
  </div>
{/if}

<style>
  .stack-pill {
    display: flex;
    align-items: center;
    max-width: 320px;
    border: 1px solid var(--border-accent);
    border-radius: 14px;
    background: var(--bg-base);
    overflow: hidden;
  }
  .stack-pill.failed {
    border-color: var(--danger);
  }
  .open {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    padding: 4px 10px;
    background: none;
    border: none;
    color: var(--text-primary);
    font: inherit;
    font-size: var(--fs-sm);
    cursor: pointer;
  }
  .open:hover:not(:disabled) {
    background: var(--bg-row-hover);
  }
  .done .open {
    padding-right: 4px;
  }
  .label {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .icon {
    font-weight: 700;
    flex-shrink: 0;
  }
  .icon.ok {
    color: var(--success);
  }
  .icon.bad {
    color: var(--danger);
  }
  .dismiss {
    padding: 4px 8px 4px 4px;
    background: none;
    border: none;
    color: var(--text-secondary);
    font-size: var(--fs-xs);
    cursor: pointer;
  }
  .dismiss:hover {
    color: var(--text-primary);
  }
  .spinner {
    width: 11px;
    height: 11px;
    flex-shrink: 0;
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
