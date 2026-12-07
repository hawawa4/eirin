<script lang="ts">
  import { onMount } from "svelte";
  import { CheckGraXpert, SelectGraXpertExecutable, SetGraXpertPath } from "$app";
  import type * as app from "$models/app";
  import { toast } from "../../lib/toast.svelte";

  let info = $state<app.GraXpertInfo | null>(null);
  let checking = $state(false);
  let saving = $state(false);
  let pathInput = $state("");
  let dirty = $state(false);

  onMount(() => {
    void refresh();
  });

  /** Re-checks GraXpert; returns the fresh info, or null if the check itself failed. */
  async function refresh(): Promise<app.GraXpertInfo | null> {
    checking = true;
    try {
      const fresh = await CheckGraXpert();
      info = fresh;
      pathInput = fresh.executable;
      dirty = false;
      return fresh;
    } catch (e) {
      toast.error(`Couldn't check for GraXpert: ${String(e)}`);
      return null;
    } finally {
      checking = false;
    }
  }

  async function applyPath(path: string) {
    if (saving) return;
    saving = true;
    try {
      await SetGraXpertPath(path);
      const fresh = await refresh();
      if (!fresh) return;
      if (fresh.available) toast.success("GraXpert path saved");
      else toast.error(`GraXpert path saved, but GraXpert wasn't found at "${fresh.executable}"`);
    } catch (e) {
      toast.error(`Couldn't save the GraXpert path: ${String(e)}`);
    } finally {
      saving = false;
    }
  }

  function save() {
    if (!dirty) return;
    void applyPath(pathInput.trim());
  }

  function revert() {
    pathInput = info?.executable ?? "";
    dirty = false;
  }

  async function browse() {
    let path: string;
    try {
      path = await SelectGraXpertExecutable();
    } catch (e) {
      toast.error(`Couldn't open the file picker: ${String(e)}`);
      return;
    }
    if (path) await applyPath(path);
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Enter") {
      e.preventDefault();
      save();
    } else if (e.key === "Escape" && dirty) {
      e.preventDefault();
      e.stopPropagation();
      revert();
    }
  }

  let isCustom = $derived(
    !!info &&
      info.executable !== "graxpert" &&
      info.executable !== "GraXpert" &&
      info.executable !== "",
  );
</script>

<section class="card">
  <h2 class="section-title">GraXpert</h2>
  <p class="section-desc">
    Optional. When stacking a project you can choose GraXpert's AI background extraction instead of
    Siril's, applied to every frame (several passes if you like). Eirin runs its command line, on
    the CPU.
  </p>

  <div class="gx-status" role="status">
    {#if checking || !info}
      <span class="status-dot"></span>
      <span class="status-text">Checking for GraXpert…</span>
    {:else if info.available}
      <span class="status-dot ok"></span>
      <span class="status-text ok">Found</span>
    {:else}
      <span class="status-dot err"></span>
      <span class="status-text err">Not found</span>
    {/if}
    <button
      class="btn-ghost small"
      onclick={() => refresh()}
      disabled={checking}
      title="Check again"
      aria-label="Check for GraXpert again">↺ Re-check</button
    >
  </div>

  <div class="path-row">
    <input
      class="path-input"
      type="text"
      bind:value={pathInput}
      oninput={() => (dirty = true)}
      onkeydown={onKeydown}
      onblur={save}
      placeholder="graxpert"
      spellcheck="false"
      aria-label="GraXpert executable"
      readonly={saving}
    />
    <button class="btn-secondary" onclick={browse} disabled={saving}>Browse…</button>
  </div>

  {#if isCustom && !dirty}
    <button class="btn-ghost small reset-btn" onclick={() => applyPath("")} disabled={saving}>
      Reset to default
    </button>
  {/if}

  <p class="action-hint">
    Press <kbd>Enter</kbd> to save (or just click away), <kbd>Esc</kbd> to undo. Leave blank to look
    for <code>graxpert</code> or <code>GraXpert</code> on the system PATH; use Browse to locate a release
    binary or AppImage. GraXpert downloads its AI model the first time it runs, so run it once by hand
    before the first stack.
  </p>
</section>

<style>
  .gx-status {
    display: flex;
    align-items: center;
    gap: 8px;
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

  kbd {
    font-family: monospace;
    font-size: var(--fs-xs);
    border: 1px solid var(--border);
    border-radius: 3px;
    padding: 0 4px;
    color: var(--text-primary);
  }
</style>
