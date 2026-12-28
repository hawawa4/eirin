<script lang="ts">
  // eirin-stack's own check of its setup (GPU, models, catalogues): one line,
  // with the full report behind it. It opens by itself when a check failed.
  import { NativeStackerDoctor } from "$app";
  import type * as app from "$models/app";

  let report = $state.raw<app.NativeStackerReport | null>(null);
  let error = $state("");
  let running = $state(false);

  export async function run() {
    if (running) return;
    running = true;
    error = "";
    try {
      report = await NativeStackerDoctor();
    } catch (e) {
      report = null;
      error = String(e);
    } finally {
      running = false;
    }
  }

  export function clear() {
    report = null;
    error = "";
  }

  let failed = $derived(report?.checks.some((c) => c.status === "FAIL") ?? false);
</script>

{#if error}
  <p class="error" role="alert">{error}</p>
{:else if report}
  <details open={failed}>
    <summary>
      {report.gpu ? `Stacks on ${report.gpu}` : "No GPU found: stacks on the CPU"}
      {#if failed}<span class="error">· something is missing</span>{/if}
    </summary>
    <ul>
      {#each report.checks as c (c.name)}
        <li>
          <span class="badge {c.status.toLowerCase()}">{c.status}</span>
          <span>{c.name}</span>
          <span class="detail">{c.detail}</span>
        </li>
      {/each}
    </ul>
    <button class="btn-ghost small" onclick={run} disabled={running}>
      {running ? "Checking…" : "Check again"}
    </button>
  </details>
{/if}

<style>
  summary {
    cursor: pointer;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  ul {
    list-style: none;
    margin: 8px 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: var(--fs-xs);
  }
  li {
    display: grid;
    grid-template-columns: 3.5em 9em 1fr;
    gap: 8px;
    align-items: baseline;
  }
  .detail {
    color: var(--text-secondary);
    overflow-wrap: anywhere;
    user-select: text;
  }
  .badge {
    text-align: center;
    border: 1px solid currentColor;
    border-radius: 3px;
    color: var(--text-dim);
  }
  .badge.ok {
    color: var(--success);
  }
  .badge.warn {
    color: var(--warning, #d9a400);
  }
  .badge.fail,
  .error {
    color: var(--danger);
  }
  p.error {
    margin: 0;
    font-size: var(--fs-xs);
  }
</style>
