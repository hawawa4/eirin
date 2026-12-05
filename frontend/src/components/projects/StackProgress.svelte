<script lang="ts">
  import { tick } from "svelte";
  import type * as app from "$models/app";
  import { CancelStacking, OpenWithSiril, RevealPath } from "$app";
  import { attempt, toast } from "../../lib/toast.svelte";
  import { plural } from "../../lib/utils";
  import { stackingState } from "../../lib/projects/stacking.svelte";

  interface Props {
    status: app.StackingStatus;
    sirilAvailable: boolean;
  }
  let { status, sirilAvailable }: Props = $props();

  let running = $derived(status.phase === "running");
  let nights = $derived(status.kind === "nights");
  let cancelling = $state(false);
  let showLog = $state(false);
  let logEl = $state<HTMLPreElement | null>(null);

  $effect(() => {
    if (!running) cancelling = false;
  });

  // Keep the log scrolled to the end as lines arrive.
  $effect(() => {
    void status.log.length;
    if (showLog && logEl) {
      const el = logEl;
      void tick().then(() => (el.scrollTop = el.scrollHeight));
    }
  });

  let title = $derived.by(() => {
    switch (status.phase) {
      case "running":
        return nights
          ? `Stacking night ${Math.min(status.sessionIndex + 1, status.sessionCount || 1)} of ${status.sessionCount || "…"}`
          : "Stacking…";
      case "done":
        return nights ? "Nights stacked" : "Stack finished";
      case "cancelled":
        return "Stacking cancelled";
      default:
        return "Stacking failed";
    }
  });

  function cancel() {
    cancelling = true;
    void CancelStacking();
  }

  function openInSiril(path: string) {
    toast.info("Opening in Siril…");
    void attempt(() => OpenWithSiril(path), "Couldn't open the file in Siril");
  }

  function name(path: string): string {
    return path.split(/[\\/]/).pop() ?? path;
  }
</script>

<section class="progress" class:failed={status.phase === "failed"} aria-live="polite">
  <div class="hdr">
    {#if running}<span class="spinner" aria-hidden="true"></span>{/if}
    <span class="title">{title}</span>
    {#if running && nights && status.session}<span class="session mono">{status.session}</span>{/if}
    <span class="spacer"></span>
    {#if status.logFile}
      <button
        class="btn-ghost small"
        onclick={() => void attempt(() => RevealPath(status.logFile), "Couldn't show the log")}
        >Log file</button
      >
    {/if}
    <button class="btn-ghost small" onclick={() => (showLog = !showLog)}
      >{showLog ? "Hide" : "Show"} Siril output</button
    >
    {#if running}
      <button class="btn-secondary small" disabled={cancelling} onclick={cancel}
        >{cancelling ? "Cancelling…" : "Cancel"}</button
      >
    {:else}
      <button class="btn-ghost small" onclick={() => (stackingState.dismissed = true)}
        >Dismiss</button
      >
    {/if}
  </div>

  {#if running && status.step}
    <p class="step">{status.step}</p>
  {/if}
  {#if status.error}
    <p class="error" role="alert">{status.error}</p>
  {/if}
  {#each status.warnings as w, i (i)}
    <p class="warn">{w}</p>
  {/each}

  {#if status.results.length}
    <ul class="results">
      {#each status.results as r, i (i)}
        <li class:bad={!r.ok}>
          {#if nights}<span class="mono key">{r.session}</span>{/if}
          {#if r.ok}
            <span class="ok">✓</span>
            {#if r.stackCount}
              <span class="dim"
                >{nights
                  ? `${r.stackCount} of ${plural(r.subs, "sub")}`
                  : plural(r.stackCount, "sub")} stacked</span
              >
            {/if}
            {#if r.subsDeleted}<span class="dim">· {plural(r.subsDeleted, "sub")} deleted</span
              >{/if}
            {#each r.outputs as o (o)}
              <span class="out">
                <button
                  class="file-link mono"
                  title="Show in folder"
                  onclick={() => void attempt(() => RevealPath(o), "Couldn't show the file")}
                  >{name(o)}</button
                >
                <button
                  class="btn-ghost small"
                  disabled={!sirilAvailable}
                  title={sirilAvailable
                    ? "Open just this image in Siril"
                    : "Siril not found — configure it in Settings"}
                  onclick={() => openInSiril(o)}>Open in Siril</button
                >
              </span>
            {/each}
          {:else}
            <span class="err">✗ {r.error}</span>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}

  {#if showLog}
    <pre class="log" bind:this={logEl}>{status.log.join("\n") || "No output yet."}</pre>
  {/if}
</section>

<style>
  .progress {
    margin: 12px 24px;
    padding: 10px 12px;
    border: 1px solid var(--accent);
    border-radius: 6px;
    background: var(--bg-panel);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .progress.failed {
    border-color: var(--danger);
  }
  .hdr {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .title {
    font-weight: 600;
    color: var(--text-primary);
    font-size: var(--fs-md);
  }
  .session {
    font-size: var(--fs-sm);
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
  .spinner {
    width: 12px;
    height: 12px;
    border: 2px solid var(--border-accent, var(--border));
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .step {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--accent);
  }
  .error {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--danger);
    word-break: break-word;
  }
  .warn {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--warning, #d9a441);
  }
  .results {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: var(--fs-sm);
  }
  .results li {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .key {
    color: var(--text-primary);
  }
  .ok {
    color: var(--accent);
  }
  .err {
    color: var(--danger);
    word-break: break-word;
  }
  .dim {
    color: var(--text-secondary);
  }
  .out {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .mono {
    font-family: monospace;
    word-break: break-all;
  }
  .file-link {
    background: none;
    border: none;
    padding: 0;
    font: inherit;
    font-family: monospace;
    color: var(--text-primary);
    cursor: pointer;
    text-align: left;
  }
  .file-link:hover {
    color: var(--accent);
    text-decoration: underline;
  }
  .log {
    margin: 0;
    max-height: 260px;
    overflow: auto;
    background: var(--bg-base);
    border: 1px solid var(--border);
    border-radius: 4px;
    padding: 6px 8px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    white-space: pre-wrap;
    word-break: break-word;
  }
</style>
