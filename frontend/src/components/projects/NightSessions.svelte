<script lang="ts">
  import { SvelteSet } from "svelte/reactivity";
  import type * as app from "$models/app";
  import { OpenWithSiril, RevealPath } from "$app";
  import { attempt, toast } from "../../lib/toast.svelte";
  import { plural } from "../../lib/utils";
  import { formatTotalExposure } from "../../lib/projects/stacking.svelte";

  interface Props {
    projectId: number;
    sessions: app.NightSession[];
    loading: boolean;
    error: string;
    sirilAvailable: boolean;
    /** A stack is running (anywhere): no new one can start. */
    busy: boolean;
    onretry: () => void;
    onadd: () => void;
    onstack: (sessions: app.NightSession[]) => void;
  }
  let {
    projectId,
    sessions,
    loading,
    error,
    sirilAvailable,
    busy,
    onretry,
    onadd,
    onstack,
  }: Props = $props();

  const selected = new SvelteSet<string>();
  let lastProject = -1;
  $effect(() => {
    if (projectId !== lastProject) {
      lastProject = projectId;
      selected.clear();
    }
  });
  // Drop selections of sessions that went away (subs deleted, frames removed).
  $effect(() => {
    const keys = new Set(sessions.filter(stackable).map((s) => s.key));
    for (const k of [...selected]) if (!keys.has(k)) selected.delete(k);
  });

  function stackable(s: app.NightSession): boolean {
    return s.subs - s.missing >= 2;
  }

  let stackableSessions = $derived(sessions.filter(stackable));
  let unstacked = $derived(stackableSessions.filter((s) => !s.stack));
  let chosen = $derived(sessions.filter((s) => selected.has(s.key)));
  let allSelected = $derived(
    stackableSessions.length > 0 && stackableSessions.every((s) => selected.has(s.key)),
  );

  function toggle(key: string) {
    if (selected.has(key)) selected.delete(key);
    else selected.add(key);
  }
  function toggleAll() {
    if (allSelected) selected.clear();
    else for (const s of stackableSessions) selected.add(s.key);
  }
  function selectUnstacked() {
    selected.clear();
    for (const s of unstacked) selected.add(s.key);
  }

  function openInSiril(path: string) {
    toast.info("Opening in Siril…");
    void attempt(() => OpenWithSiril(path), "Couldn't open the file in Siril");
  }
</script>

<section class="nights">
  <div class="hdr">
    <span class="title">Nights</span>
    {#if !error}<span class="count">{sessions.length}</span>{/if}
    {#if loading && sessions.length > 0}<span class="dim">Refreshing…</span>{/if}
    <span class="spacer"></span>
    <button class="btn-secondary small" onclick={onadd}>Add lights…</button>
    {#if unstacked.length > 0}
      <button class="btn-ghost small" onclick={selectUnstacked}
        >Select unstacked ({unstacked.length})</button
      >
    {/if}
    <span
      title={busy
        ? "A stack is already running"
        : sirilAvailable
          ? ""
          : "Siril not found — configure it in Settings"}
    >
      <button
        class="btn-primary small"
        disabled={chosen.length === 0 || busy || !sirilAvailable}
        onclick={() => onstack(chosen)}
        >{chosen.length ? `Stack ${plural(chosen.length, "night")}…` : "Stack nights…"}</button
      >
    </span>
  </div>

  {#if error}
    <div class="state error" role="alert">
      <span>Couldn't read the nights: {error}</span>
      <button class="btn-secondary small" onclick={onretry}>Retry</button>
    </div>
  {:else if loading && sessions.length === 0}
    <div class="state">Loading nights…</div>
  {:else if sessions.length === 0}
    <div class="state">
      No lights yet. Add the subs of an object (all nights at once): they are grouped into one
      folder per night, telescope and filter, ready to stack.
    </div>
  {:else}
    <table class="tbl">
      <thead>
        <tr>
          <th class="col-check">
            <input
              type="checkbox"
              checked={allSelected}
              disabled={stackableSessions.length === 0}
              onchange={toggleAll}
              aria-label="Select all nights"
            />
          </th>
          <th>Night</th>
          <th>Object</th>
          <th>Scope</th>
          <th>Filter</th>
          <th class="num">Subs</th>
          <th class="num">Exposure</th>
          <th>Stack</th>
        </tr>
      </thead>
      <tbody>
        {#each sessions as s (s.key)}
          {@const can = stackable(s)}
          <tr class:selected={selected.has(s.key)} class:done={!!s.stack}>
            <td class="col-check">
              <input
                type="checkbox"
                checked={selected.has(s.key)}
                disabled={!can}
                onchange={() => toggle(s.key)}
                aria-label="Select night {s.night}"
              />
            </td>
            <td class="mono" title={s.key}>{s.night}</td>
            <td>{s.object || "—"}</td>
            <td>{s.telescope || "—"}</td>
            <td>{s.filter || "—"}</td>
            <td class="num">
              {s.subs}{#if s.missing}<span class="warn" title="Library files missing">
                  ({s.missing} missing)</span
                >{/if}
            </td>
            <td class="num">{s.subs ? formatTotalExposure(s.exposure) : "—"}</td>
            <td class="stack-cell">
              {#if s.stack}
                <span class="ok" title={s.stack.path}>✓</span>
                <span class="dim"
                  >{s.stack.stackCount ? plural(s.stack.stackCount, "sub") : ""}</span
                >
                {#if s.stack.subsDeleted}<span class="badge">subs deleted</span>{/if}
                {#if s.stack.exists}
                  <button
                    class="btn-ghost tiny"
                    disabled={!sirilAvailable}
                    title="Open just this stack in Siril"
                    onclick={() => openInSiril(s.stack!.path)}>Open in Siril</button
                  >
                  <button
                    class="btn-ghost tiny"
                    title={s.stack.path}
                    onclick={() =>
                      void attempt(() => RevealPath(s.stack!.path), "Couldn't show the file")}
                    >Show</button
                  >
                {:else}
                  <span class="warn">file gone</span>
                {/if}
              {:else}
                <span class="dim">not stacked</span>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .nights {
    border-bottom: 1px solid var(--border);
  }
  .hdr {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 24px;
    background: var(--bg-panel);
    border-bottom: 1px solid var(--border);
  }
  .title {
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-secondary);
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .count {
    font-size: var(--fs-sm);
    color: var(--accent);
  }
  .spacer {
    flex: 1;
  }
  .small {
    font-size: var(--fs-xs);
    padding: 3px 10px;
    margin-right: 0;
  }
  .tiny {
    font-size: var(--fs-xs);
    padding: 1px 6px;
    margin-right: 0;
  }
  .state {
    padding: 16px 24px;
    font-size: var(--fs-md);
    color: var(--text-secondary);
    display: flex;
    align-items: center;
    gap: 12px;
    line-height: 1.5;
  }
  .state.error {
    color: var(--danger);
  }
  .tbl {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--fs-md);
  }
  .tbl th {
    padding: 5px 10px;
    text-align: left;
    font-size: var(--fs-xs);
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--text-secondary);
    background: var(--bg-panel);
    border-bottom: 1px solid var(--border);
  }
  .tbl td {
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    color: var(--text-primary);
  }
  .tbl tr.selected td {
    background: var(--bg-row-hover);
  }
  .col-check {
    width: 28px;
    padding-left: 24px !important;
  }
  .col-check input {
    accent-color: var(--accent);
    cursor: pointer;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .mono {
    font-family: monospace;
  }
  .stack-cell {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .ok {
    color: var(--accent);
  }
  .dim {
    color: var(--text-secondary);
    font-size: var(--fs-sm);
  }
  .warn {
    color: var(--warning, #d9a441);
    font-size: var(--fs-sm);
  }
  .badge {
    font-size: var(--fs-xs);
    padding: 0 6px;
    border-radius: 8px;
    border: 1px solid var(--border);
    color: var(--text-secondary);
  }
</style>
