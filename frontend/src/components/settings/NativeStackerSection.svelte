<script lang="ts">
  import { onMount } from "svelte";
  import {
    CheckNativeStacker,
    NativeStackerDoctor,
    SelectNativeStackerExecutable,
    SetNativeStackerPath,
  } from "$app";
  import type * as app from "$models/app";
  import { toast } from "../../lib/toast.svelte";

  let info = $state<app.NativeStackerInfo | null>(null);
  let report = $state<app.NativeStackerReport | null>(null);
  let reportError = $state("");
  let checking = $state(false);
  let diagnosing = $state(false);
  let saving = $state(false);

  let exeInput = $state("");
  let exeDirty = $state(false);

  onMount(() => void refresh(true));

  /** Looks for the stacker again and, if found, runs its own check. */
  async function refresh(diagnose: boolean): Promise<app.NativeStackerInfo | null> {
    checking = true;
    try {
      const fresh = await CheckNativeStacker();
      info = fresh;
      exeInput = fresh.executable;
      exeDirty = false;
      if (diagnose && fresh.available) void doctor();
      if (!fresh.available) report = null;
      return fresh;
    } catch (e) {
      toast.error(`Couldn't check for eirin-stack: ${String(e)}`);
      return null;
    } finally {
      checking = false;
    }
  }

  async function doctor() {
    if (diagnosing) return;
    diagnosing = true;
    reportError = "";
    try {
      report = await NativeStackerDoctor();
    } catch (e) {
      report = null;
      reportError = String(e);
    } finally {
      diagnosing = false;
    }
  }

  async function applyExe(path: string) {
    if (saving) return;
    saving = true;
    try {
      await SetNativeStackerPath(path);
      const fresh = await refresh(true);
      if (!fresh) return;
      if (fresh.available) toast.success("eirin-stack path saved");
      else toast.error(`Path saved, but eirin-stack wasn't found at "${fresh.executable}"`);
    } catch (e) {
      toast.error(`Couldn't save the eirin-stack path: ${String(e)}`);
    } finally {
      saving = false;
    }
  }

  async function browse(pick: () => Promise<string>, apply: (p: string) => Promise<void>) {
    let path: string;
    try {
      path = await pick();
    } catch (e) {
      toast.error(`Couldn't open the file picker: ${String(e)}`);
      return;
    }
    if (path) await apply(path);
  }

  function keys(e: KeyboardEvent, save: () => void, revert: () => void, dirty: boolean) {
    if (e.key === "Enter") {
      e.preventDefault();
      save();
    } else if (e.key === "Escape" && dirty) {
      e.preventDefault();
      e.stopPropagation();
      revert();
    }
  }

  const saveExe = () => exeDirty && void applyExe(exeInput.trim());
  const revertExe = () => {
    exeInput = info?.executable ?? "";
    exeDirty = false;
  };

  let isCustom = $derived(
    !!info && !["eirin-stack", "eirin-stack.exe", ""].includes(info.executable),
  );
</script>

<section class="card">
  <h2 class="section-title">Native stacker</h2>
  <p class="section-desc">
    Optional. <code>eirin-stack</code> is Eirin's own stacker: it stacks a project's lights on the GPU,
    weighting each sub by its noise, then removes the background (GraXpert's AI model, once on the stack)
    and colour-calibrates it (SPCC), much faster than Siril. Choose it as the engine in a project's Stack
    form. Merging stacks still uses Siril.
  </p>

  <div class="ns-status" role="status">
    {#if checking || !info}
      <span class="status-dot"></span>
      <span class="status-text">Checking for eirin-stack…</span>
    {:else if info.available}
      <span class="status-dot ok"></span>
      <span class="status-text ok"
        >Found{report?.version ? ` (version ${report.version})` : ""}</span
      >
    {:else}
      <span class="status-dot err"></span>
      <span class="status-text err">Not found</span>
    {/if}
    <button
      class="btn-ghost small"
      onclick={() => refresh(true)}
      disabled={checking || diagnosing}
      title="Check again"
      aria-label="Check for eirin-stack again">↺ Re-check</button
    >
  </div>

  <div class="path-row">
    <input
      class="path-input"
      type="text"
      bind:value={exeInput}
      oninput={() => (exeDirty = true)}
      onkeydown={(e) => keys(e, saveExe, revertExe, exeDirty)}
      onblur={saveExe}
      placeholder="eirin-stack"
      spellcheck="false"
      aria-label="eirin-stack executable"
      readonly={saving}
    />
    <button
      class="btn-secondary"
      onclick={() => browse(SelectNativeStackerExecutable, applyExe)}
      disabled={saving}>Browse…</button
    >
  </div>
  {#if isCustom && !exeDirty}
    <button class="btn-ghost small reset-btn" onclick={() => applyExe("")} disabled={saving}>
      Reset to default
    </button>
  {/if}

  {#if info?.available}
    <div class="report">
      <div class="report-head">
        <span>Setup check</span>
        <button class="btn-ghost small" onclick={doctor} disabled={diagnosing}>
          {diagnosing ? "Checking…" : "Run again"}
        </button>
      </div>
      {#if reportError}
        <p class="status-text err">{reportError}</p>
      {:else if report}
        <ul class="checks">
          {#each report.checks as c (c.name)}
            <li>
              <span class="badge {c.status.toLowerCase()}">{c.status}</span>
              <span class="check-name">{c.name}</span>
              <span class="check-detail">{c.detail}</span>
            </li>
          {/each}
        </ul>
        <p class="action-hint">
          Models and star catalogues are kept in <code>{report.cache_dir}</code>. Missing ones are
          downloaded by <code>eirin-stack fetch</code> (or on the first stack that needs them).
        </p>
      {/if}
    </div>
  {/if}

  <p class="action-hint">
    Press <kbd>Enter</kbd> to save (or just click away), <kbd>Esc</kbd> to undo. Leave the executable
    blank to look next to Eirin, then on the system PATH.
  </p>
</section>

<style>
  .ns-status,
  .report-head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .report-head span {
    flex: 1;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }

  .status-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;
    background: var(--text-dim);
  }
  .status-dot.ok {
    background: var(--success);
  }
  .status-dot.err {
    background: var(--danger);
  }

  .status-text {
    flex: 1;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }
  .status-text.ok {
    color: var(--success);
  }
  .status-text.err {
    color: var(--danger);
  }

  .reset-btn {
    align-self: flex-start;
  }

  .report {
    display: flex;
    flex-direction: column;
    gap: 6px;
    border: 1px solid var(--border);
    border-radius: 6px;
    padding: 8px 10px;
  }

  .checks {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: var(--fs-sm);
  }
  .checks li {
    display: grid;
    grid-template-columns: 3.5em 8em 1fr;
    gap: 8px;
    align-items: baseline;
  }
  .check-name {
    color: var(--text-primary);
  }
  .check-detail {
    color: var(--text-secondary);
    overflow-wrap: anywhere;
  }

  .badge {
    font-size: var(--fs-xs);
    font-weight: 600;
    text-align: center;
    border-radius: 3px;
    padding: 0 4px;
    color: var(--text-dim);
    border: 1px solid currentColor;
  }
  .badge.ok {
    color: var(--success);
  }
  .badge.warn {
    color: var(--warning, #d9a400);
  }
  .badge.fail {
    color: var(--danger);
  }

  kbd {
    font-family: monospace;
    font-size: var(--fs-xs);
    border: 1px solid var(--border);
    border-radius: 3px;
    padding: 0 4px;
    color: var(--text-primary);
  }
</style>
