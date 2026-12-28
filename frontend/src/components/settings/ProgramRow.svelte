<script lang="ts" generics="T extends { executable: string; available: boolean }">
  // An external program: whether it was found, and where. The path saves on
  // Enter or when the field loses focus; Escape puts the old one back.
  import { onMount, type Snippet } from "svelte";
  import { toast } from "../../lib/toast.svelte";
  import SettingRow from "./SettingRow.svelte";

  interface Props {
    name: string;
    hint: string;
    /** What the program is called when no path is set. */
    defaultNames: string[];
    check: () => Promise<T>;
    save: (path: string) => Promise<void>;
    pick: () => Promise<string>;
    /** Shown once found ("1.4.4"). */
    version?: (info: T) => string;
    onchecked?: (info: T) => void;
    details?: Snippet;
  }
  let { name, hint, defaultNames, check, save, pick, version, onchecked, details }: Props =
    $props();

  let info = $state.raw<T | null>(null);
  let checking = $state(false);
  let saving = $state(false);
  let path = $state("");
  let dirty = $state(false);

  onMount(() => void refresh());

  /** Looks for the program again; null if the check itself failed. */
  async function refresh(): Promise<T | null> {
    checking = true;
    try {
      const fresh = await check();
      info = fresh;
      path = fresh.executable;
      dirty = false;
      onchecked?.(fresh);
      return fresh;
    } catch (e) {
      toast.error(`Couldn't check for ${name}: ${String(e)}`);
      return null;
    } finally {
      checking = false;
    }
  }

  async function apply(to: string) {
    if (saving) return;
    saving = true;
    try {
      await save(to);
      const fresh = await refresh();
      if (!fresh) return;
      if (fresh.available) toast.success(`${name} found`);
      else toast.error(`Path saved, but ${name} wasn't found at "${fresh.executable}"`);
    } catch (e) {
      toast.error(`Couldn't save the ${name} path: ${String(e)}`);
    } finally {
      saving = false;
    }
  }

  function commit() {
    if (dirty) void apply(path.trim());
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === "Enter") {
      e.preventDefault();
      commit();
    } else if (e.key === "Escape" && dirty) {
      e.preventDefault();
      e.stopPropagation();
      path = info?.executable ?? "";
      dirty = false;
    }
  }

  async function browse() {
    let chosen: string;
    try {
      chosen = await pick();
    } catch (e) {
      toast.error(`Couldn't open the file picker: ${String(e)}`);
      return;
    }
    if (chosen) await apply(chosen);
  }

  let isDefault = $derived(!info || ["", ...defaultNames].includes(info.executable));
  let found = $derived(checking || !info ? null : info.available);
</script>

<SettingRow label={name} {hint} below={details}>
  {#snippet status()}
    <span class="status" class:ok={found} class:err={found === false} role="status">
      {#if found === null}
        Checking…
      {:else if found}
        {(info && version?.(info)) || "Found"}
      {:else}
        Not found
      {/if}
    </span>
  {/snippet}
  <input
    class="path-field"
    type="text"
    bind:value={path}
    oninput={() => (dirty = true)}
    {onkeydown}
    onblur={commit}
    placeholder={defaultNames[0]}
    title="Enter saves, Esc undoes. Leave it empty to find {name} automatically."
    spellcheck="false"
    aria-label="{name} executable"
    readonly={saving}
  />
  <button class="btn-ghost small" onclick={browse} disabled={saving}>Browse…</button>
  {#if !isDefault}
    <button
      class="btn-ghost small"
      onclick={() => apply("")}
      disabled={saving}
      title="Forget this path and find {name} automatically">Auto</button
    >
  {/if}
  <button
    class="btn-ghost small"
    onclick={() => refresh()}
    disabled={checking}
    title="Look for {name} again"
    aria-label="Look for {name} again">↺</button
  >
</SettingRow>

<style>
  .status {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .status::before {
    content: "";
    display: inline-block;
    width: 7px;
    height: 7px;
    margin-right: 5px;
    border-radius: 50%;
    background: var(--text-dim);
  }
  .status.ok::before {
    background: var(--success);
  }
  .status.err {
    color: var(--danger);
  }
  .status.err::before {
    background: var(--danger);
  }
</style>
