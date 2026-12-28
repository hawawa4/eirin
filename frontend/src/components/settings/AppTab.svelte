<script lang="ts">
  import { BackupDatabase } from "$app";
  import { copyPath } from "../../lib/clipboard";
  import { revealPath } from "../../lib/shell/fileActions";
  import { ui, type UiScale } from "../../lib/uiState.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";
  import UpdatesRow from "./UpdatesRow.svelte";

  interface Props {
    dbPath: string;
    indexRunning: boolean;
  }
  let { dbPath, indexRunning }: Props = $props();

  const SCALES: { value: UiScale; label: string }[] = [
    { value: 14, label: "Small" },
    { value: 16, label: "Default" },
    { value: 18, label: "Large" },
  ];

  let backingUp = $state(false);
  /** Last backup outcome; stays visible until the next one. */
  let backup = $state<{ path: string; error: string } | null>(null);

  async function backUp() {
    backingUp = true;
    backup = null;
    try {
      backup = { path: await BackupDatabase(), error: "" };
    } catch (e) {
      backup = { path: "", error: String(e) };
    } finally {
      backingUp = false;
    }
  }
</script>

<SettingGroup title="Eirin">
  <UpdatesRow {indexRunning} />
  <SettingRow label="Text size" hint="Ctrl + and Ctrl − work anywhere">
    <div class="scales" role="group" aria-label="Text size">
      {#each SCALES as s (s.value)}
        <button
          class="tool-btn"
          class:active={ui.uiScale === s.value}
          aria-pressed={ui.uiScale === s.value}
          onclick={() => (ui.uiScale = s.value)}>{s.label}</button
        >
      {/each}
    </div>
  </SettingRow>
</SettingGroup>

<SettingGroup title="Database">
  <SettingRow label="File" hint="Frame details and settings">
    <span class="value mono" title={dbPath}>{dbPath}</span>
    <button class="btn-ghost small" onclick={() => revealPath(dbPath)} disabled={!dbPath}>
      Show
    </button>
    <button class="btn-ghost small" onclick={() => copyPath(dbPath)} disabled={!dbPath}>
      Copy path
    </button>
  </SettingRow>
  <SettingRow label="Backup" hint="Automatic every 30 min, kept 48 h. Yours are never deleted.">
    <button class="btn-ghost small" onclick={backUp} disabled={backingUp}>
      {backingUp ? "Backing up…" : "Back up now"}
    </button>
    {#snippet below()}
      {#if backup?.error}
        <p class="error" role="alert">Backup failed: {backup.error}</p>
      {:else if backup}
        <div class="saved" role="status">
          <span class="value mono" title={backup.path}>Saved to {backup.path}</span>
          <button class="btn-ghost small" onclick={() => revealPath(backup!.path)}>Show</button>
        </div>
      {/if}
    {/snippet}
  </SettingRow>
</SettingGroup>

<style>
  .scales {
    display: flex;
    gap: 4px;
  }
  .scales button {
    font-size: var(--fs-sm);
    padding: 4px 12px;
  }
  .saved {
    display: flex;
    align-items: center;
    gap: 8px;
  }
</style>
