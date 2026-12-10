<script lang="ts">
  import { SvelteMap, SvelteSet } from "svelte/reactivity";
  import type * as app from "$models/app";
  import {
    CreateStackQueueProjects,
    MarkStackQueueDone,
    SetStackQueueSettings,
    UndoStackQueueDone,
  } from "$app";
  import { toast } from "../../lib/toast.svelte";
  import { plural } from "../../lib/utils";
  import { formatTotalExposure } from "../../lib/projects/stacking.svelte";
  import {
    describeCreated,
    formatNight,
    formatQueueDate,
    queueLabel,
  } from "../../lib/projects/stackQueue";

  type Settings = app.StackQueue["settings"];

  interface Props {
    queue: app.StackQueue | null;
    loading: boolean;
    error: string;
    rootFolder: string;
    projectsFolder: string;
    onretry: () => void;
    /** The queue changed (settings, done marks): reload it. */
    onchanged: () => void;
    /** Projects were created from the queue. */
    oncreated: (projects: app.Project[]) => void;
    onopenproject: (id: number) => void;
  }
  let {
    queue,
    loading,
    error,
    rootFolder,
    projectsFolder,
    onretry,
    onchanged,
    oncreated,
    onopenproject,
  }: Props = $props();

  let entries = $derived(queue?.entries ?? []);
  let done = $derived(queue?.done ?? []);

  // ── Settings ──────────────────────────────────────────────────────────────
  let minNights = $state(2);
  let windowDays = $state(30);
  let doneDays = $state(30);
  let kind = $state<string>("standard");
  let sameSpot = $state(true);
  $effect(() => {
    const s = queue?.settings;
    if (!s) return;
    minNights = s.minNights;
    windowDays = s.windowDays;
    doneDays = s.doneDays;
    kind = s.kind;
    sameSpot = !s.separateNames;
  });

  async function saveSettings(patch: Partial<Settings>) {
    const s = queue?.settings;
    if (!s) return;
    try {
      await SetStackQueueSettings({ ...s, ...patch });
    } catch (e) {
      toast.error(`Couldn't save the queue settings: ${String(e)}`);
    }
    onchanged();
  }

  // ── Selection and names ───────────────────────────────────────────────────
  const selected = new SvelteSet<string>();
  /** Names the user typed, by entry key (otherwise the suggested name). */
  const names = new SvelteMap<string, string>();

  // Forget entries that left the queue.
  $effect(() => {
    const keys = new Set(entries.map((e) => e.key));
    for (const k of [...selected]) if (!keys.has(k)) selected.delete(k);
    for (const k of [...names.keys()]) if (!keys.has(k)) names.delete(k);
  });

  let chosen = $derived(entries.filter((e) => selected.has(e.key)));
  let allSelected = $derived(entries.length > 0 && entries.every((e) => selected.has(e.key)));

  function toggle(key: string) {
    if (selected.has(key)) selected.delete(key);
    else selected.add(key);
  }
  function toggleAll() {
    if (allSelected) selected.clear();
    else for (const e of entries) selected.add(e.key);
  }
  function nameOf(e: app.StackQueueEntry): string {
    return names.get(e.key) ?? e.suggestedName;
  }

  // ── Actions ───────────────────────────────────────────────────────────────
  let creating = $state(false);

  async function create() {
    if (chosen.length === 0 || creating) return;
    creating = true;
    try {
      const items = chosen.map((e) => ({ key: e.key, name: nameOf(e).trim() }));
      const results = (await CreateStackQueueProjects(items, kind)) ?? [];
      const made = results.flatMap((r) => (r.project ? [r.project] : []));
      for (const r of results) {
        const e = entries.find((x) => x.key === r.key);
        const what = e ? queueLabel(e) : "an entry";
        if (r.error) toast.error(`${what}: ${r.error}`);
        if (r.project) {
          selected.delete(r.key);
          names.delete(r.key);
        }
      }
      if (made.length > 0) {
        const only = made.length === 1 ? made[0] : null;
        toast.success(describeCreated(results), {
          action: only ? { label: "Open", run: () => onopenproject(only.id) } : undefined,
        });
        oncreated(made);
      }
    } catch (e) {
      toast.error(`Couldn't create the projects: ${String(e)}`);
    } finally {
      creating = false;
      onchanged();
    }
  }

  async function markDone(e: app.StackQueueEntry) {
    try {
      await MarkStackQueueDone(e.key);
      toast.info(`${queueLabel(e)} is done for ${plural(doneDays, "day")}`, {
        action: { label: "Undo", run: () => void undoDone(e.keys ?? [e.key]) },
      });
    } catch (err) {
      toast.error(`Couldn't mark it done: ${String(err)}`);
    }
    onchanged();
  }

  async function undoDone(keys: string[]) {
    try {
      await UndoStackQueueDone(keys);
    } catch (err) {
      toast.error(`Couldn't undo: ${String(err)}`);
    }
    onchanged();
  }

  let createReason = $derived(
    !projectsFolder
      ? "Set a Projects folder in Settings first"
      : chosen.length === 0
        ? "Select the entries to make projects of"
        : "",
  );
</script>

<section class="queue">
  <div class="hdr">
    <span class="title">Stack queue</span>
    {#if queue && !error}<span class="count">{entries.length}</span>{/if}
    {#if loading && queue}<span class="dim">Refreshing…</span>{/if}
    <span class="spacer"></span>
    <div class="kind" role="radiogroup" aria-label="Type of the new projects">
      <span class="dim">New projects:</span>
      {#each [["standard", "Standard"], ["nightly", "Per-night stacking"]] as [value, label] (value)}
        <label class="seg" class:active={kind === value}>
          <input
            type="radio"
            name="queueKind"
            {value}
            bind:group={kind}
            onchange={() => void saveSettings({ kind: value })}
          />{label}
        </label>
      {/each}
    </div>
    <span title={createReason}>
      <button
        class="btn-primary small"
        disabled={!!createReason || creating}
        onclick={() => void create()}
        >{creating
          ? "Creating…"
          : chosen.length
            ? `Create ${plural(chosen.length, "project")}`
            : "Create projects"}</button
      >
    </span>
  </div>

  <div class="settings">
    Objects shot on at least
    <input
      type="number"
      min="1"
      max="365"
      bind:value={minNights}
      onchange={() => void saveSettings({ minNights })}
      aria-label="Minimum nights"
    />
    nights in the last
    <input
      type="number"
      min="1"
      max="3650"
      bind:value={windowDays}
      onchange={() => void saveSettings({ windowDays })}
      aria-label="Days to look back"
    />
    days, per telescope and filter. <strong>Done</strong> hides an entry for
    <input
      type="number"
      min="1"
      max="3650"
      bind:value={doneDays}
      onchange={() => void saveSettings({ doneDays })}
      aria-label="Days an entry stays done"
    />
    days; after that, only nights shot since bring it back.
    <label
      class="opt"
      title="Shots of the same area count as one object even when tagged with different names (e.g. NGC 7293 and C 63), going by where the subs point and the telescope's field"
    >
      <input
        type="checkbox"
        bind:checked={sameSpot}
        onchange={() => void saveSettings({ separateNames: !sameSpot })}
      />
      Group names shot at the same spot
    </label>
  </div>

  {#if !rootFolder}
    <div class="state">Choose a library root folder in Settings first.</div>
  {:else if error}
    <div class="state error" role="alert">
      <span>Couldn't build the queue: {error}</span>
      <button class="btn-secondary small" onclick={onretry}>Retry</button>
    </div>
  {:else if !queue}
    <div class="state">Looking for recent nights…</div>
  {:else if entries.length === 0}
    <div class="state">
      Nothing in the queue. An object shows up here once you've shot it on at least {plural(
        minNights,
        "night",
      )} in the last {plural(windowDays, "day")} with the same telescope and filter (light frames in the
      library, not rejected){sameSpot ? "; names shot at the same spot count as one object" : ""}.
    </div>
  {:else}
    <table class="tbl">
      <thead>
        <tr>
          <th class="col-check">
            <input
              type="checkbox"
              checked={allSelected}
              onchange={toggleAll}
              aria-label="Select all entries"
            />
          </th>
          <th>Object</th>
          <th>Nights</th>
          <th class="num">Subs</th>
          <th class="num">Exposure</th>
          <th>Project name</th>
          <th>Last project</th>
          <th></th>
        </tr>
      </thead>
      <tbody>
        {#each entries as e (e.key)}
          <tr class:selected={selected.has(e.key)}>
            <td class="col-check">
              <input
                type="checkbox"
                checked={selected.has(e.key)}
                onchange={() => toggle(e.key)}
                aria-label="Select {queueLabel(e)}"
              />
            </td>
            <td>
              <span class="obj">
                <span class="object">{e.object}</span>
                {#if e.also?.length}
                  <span
                    class="also"
                    title="Shot at the same spot under these names too; their subs are part of this entry"
                    >also tagged {e.also.join(", ")}</span
                  >
                {/if}
                <span class="dim">{[e.telescope, e.filter].filter(Boolean).join(" · ") || "—"}</span
                >
              </span>
            </td>
            <td>
              <span class="nights">
                {#each e.nights as n (n.night)}
                  <span
                    class="night"
                    title="{formatQueueDate(n.night)}: {plural(
                      n.subs,
                      'sub',
                    )}, {formatTotalExposure(n.exposure)}">{formatNight(n.night)}</span
                  >
                {/each}
              </span>
            </td>
            <td class="num">{e.subs}</td>
            <td class="num">{formatTotalExposure(e.exposure)}</td>
            <td>
              <input
                class="name"
                type="text"
                value={nameOf(e)}
                oninput={(ev) => {
                  names.set(e.key, ev.currentTarget.value);
                  selected.add(e.key);
                }}
                aria-label="Project name for {queueLabel(e)}"
              />
            </td>
            <td>
              {#if e.lastProject}
                {@const p = e.lastProject}
                <button
                  class="btn-ghost tiny last"
                  title="{p.name}, created {formatQueueDate(p.createdAt)}"
                  onclick={() => onopenproject(p.id)}>{p.name}</button
                >
              {:else}
                <span class="dim">—</span>
              {/if}
            </td>
            <td class="actions">
              <button
                class="btn-ghost tiny"
                title="Hide it for {plural(
                  doneDays,
                  'day',
                )}; only nights shot after now bring it back"
                onclick={() => void markDone(e)}>Done</button
              >
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}

  {#if done.length > 0}
    <details class="done">
      <summary>Done <span class="count">{done.length}</span></summary>
      <ul>
        {#each done as d (d.key)}
          <li>
            <span class="object">{queueLabel(d)}</span>
            <span class="dim"
              >done {formatQueueDate(d.doneAt)}, hidden until {formatQueueDate(d.doneUntil)}</span
            >
            <button
              class="btn-ghost tiny"
              title="Back into the queue, with all its nights"
              onclick={() => void undoDone(d.keys ?? [d.key])}>Undo</button
            >
          </li>
        {/each}
      </ul>
    </details>
  {/if}
</section>

<style>
  .queue {
    display: flex;
    flex-direction: column;
  }
  .hdr {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 24px;
    background: var(--bg-panel);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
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
  .kind {
    display: flex;
    align-items: center;
    gap: 4px;
    margin-right: 8px;
  }
  .seg {
    position: relative;
    font-size: var(--fs-xs);
    padding: 2px 8px;
    border: 1px solid var(--border);
    border-radius: 4px;
    cursor: pointer;
    color: var(--text-secondary);
  }
  .seg.active {
    border-color: var(--accent);
    color: var(--text-primary);
  }
  .seg input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .settings {
    padding: 10px 24px;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    line-height: 2;
    border-bottom: 1px solid var(--border);
  }
  .settings strong {
    color: var(--text-primary);
    font-weight: 500;
  }
  input[type="number"],
  input[type="text"] {
    background: var(--bg-base);
    border: 1px solid var(--border);
    border-radius: 4px;
    color: var(--text-primary);
    font-size: var(--fs-sm);
    padding: 2px 6px;
    outline: none;
  }
  input[type="number"] {
    width: 60px;
  }
  input:focus {
    border-color: var(--accent);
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
    vertical-align: middle;
  }
  .tbl tr.selected td {
    background: var(--bg-row-hover);
  }
  .col-check {
    width: 28px;
    padding-left: 24px !important;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .obj {
    display: flex;
    flex-direction: column;
  }
  .object {
    color: var(--text-primary);
  }
  .also {
    font-size: var(--fs-sm);
    color: var(--accent);
  }
  .opt {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: 12px;
    color: var(--text-primary);
    cursor: pointer;
    white-space: nowrap;
  }
  .nights {
    display: flex;
    flex-wrap: wrap;
    gap: 3px;
  }
  .night {
    font-size: var(--fs-xs);
    padding: 0 6px;
    border-radius: 8px;
    border: 1px solid var(--border);
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .name {
    width: 100%;
    min-width: 240px;
  }
  .last {
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .actions {
    text-align: right;
    padding-right: 24px !important;
  }
  .dim {
    color: var(--text-secondary);
    font-size: var(--fs-sm);
  }
  .done {
    padding: 10px 24px;
    font-size: var(--fs-sm);
  }
  .done summary {
    cursor: pointer;
    color: var(--text-secondary);
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    font-size: var(--fs-xs);
  }
  .done ul {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .done li {
    display: flex;
    align-items: center;
    gap: 10px;
  }
</style>
