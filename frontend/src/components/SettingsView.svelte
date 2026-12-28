<script lang="ts">
  import type { AppInfo, SirilInfo } from "../lib/types";
  import { SETTINGS_TABS, settingsNav } from "../lib/shell/settingsNav.svelte";
  import AgentsTab from "./settings/AgentsTab.svelte";
  import AppTab from "./settings/AppTab.svelte";
  import LibraryTab from "./settings/LibraryTab.svelte";
  import ProgramsTab from "./settings/ProgramsTab.svelte";
  import SharingTab from "./settings/SharingTab.svelte";

  interface Props {
    rootFolder: string;
    projectsFolder: string;
    appInfo: AppInfo;
    indexRunning: boolean;
    onselectfolder: () => void;
    /** Scan for new files (non-forced). */
    onbuildindex: () => void;
    /** Re-read every file (forced). */
    onrebuildindex: () => void;
    onsirilchange: (info: SirilInfo) => void;
    onprojectsfolderset: (path: string) => void;
  }

  let {
    rootFolder,
    projectsFolder,
    appInfo,
    indexRunning,
    onselectfolder,
    onbuildindex,
    onrebuildindex,
    onsirilchange,
    onprojectsfolderset,
  }: Props = $props();

  function onTabKeydown(e: KeyboardEvent) {
    const step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const n = SETTINGS_TABS.length;
    const next = (SETTINGS_TABS.findIndex((t) => t.id === settingsNav.tab) + step + n) % n;
    settingsNav.tab = SETTINGS_TABS[next].id;
    document.getElementById(`settings-tab-${settingsNav.tab}`)?.focus();
  }
</script>

<div class="settings-view">
  <div class="tabs" role="tablist" aria-label="Settings" aria-orientation="vertical">
    {#each SETTINGS_TABS as t (t.id)}
      <button
        id="settings-tab-{t.id}"
        role="tab"
        aria-selected={settingsNav.tab === t.id}
        aria-controls="settings-panel-{t.id}"
        tabindex={settingsNav.tab === t.id ? 0 : -1}
        onclick={() => (settingsNav.tab = t.id)}
        onkeydown={onTabKeydown}>{t.label}</button
      >
    {/each}
  </div>

  <!-- Every tab stays mounted, so an update download or a backup survives a switch. -->
  <div class="panels">
    {#each SETTINGS_TABS as t (t.id)}
      <div
        class="panel"
        id="settings-panel-{t.id}"
        role="tabpanel"
        aria-labelledby="settings-tab-{t.id}"
        hidden={settingsNav.tab !== t.id}
      >
        {#if t.id === "library"}
          <LibraryTab
            {rootFolder}
            {projectsFolder}
            {indexRunning}
            {onselectfolder}
            onscan={onbuildindex}
            onrescanall={onrebuildindex}
            {onprojectsfolderset}
          />
        {:else if t.id === "programs"}
          <ProgramsTab {onsirilchange} />
        {:else if t.id === "sharing"}
          <SharingTab {appInfo} />
        {:else if t.id === "agents"}
          <AgentsTab />
        {:else}
          <AppTab dbPath={appInfo.dbPath} {indexRunning} />
        {/if}
      </div>
    {/each}
  </div>
</div>

<style>
  .settings-view {
    flex: 1;
    display: flex;
    justify-content: center;
    gap: 24px;
    padding: 24px;
    overflow: hidden;
    background: var(--bg-base);
  }

  .tabs {
    flex: 0 0 150px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .tabs button {
    padding: 7px 12px;
    background: transparent;
    border: none;
    border-radius: 6px;
    color: var(--text-secondary);
    font-size: var(--fs-md);
    text-align: left;
    cursor: pointer;
  }
  .tabs button:hover {
    color: var(--text-primary);
    background: var(--bg-row);
  }
  .tabs button[aria-selected="true"] {
    color: var(--text-primary);
    background: var(--bg-row-hover);
  }

  .panels {
    flex: 0 1 820px;
    min-width: 0;
    overflow-y: auto;
  }
  .panel {
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  .panel[hidden] {
    display: none;
  }

  /* ── Shared by the components in ./settings/ ──────────────────────────── */

  .panels :global(.value) {
    flex: 1;
    min-width: 0;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    user-select: text;
  }
  .panels :global(.value.end) {
    text-align: right;
    color: var(--text-secondary);
  }
  .panels :global(.value.error),
  .panels :global(p.error) {
    color: var(--danger);
  }
  .panels :global(p.error),
  .panels :global(.note) {
    margin: 0;
    font-size: var(--fs-xs);
    line-height: 1.5;
    user-select: text;
  }
  .panels :global(.note) {
    color: var(--text-secondary);
  }
  .panels :global(.mono),
  .panels :global(code) {
    font-family: monospace;
  }
  .panels :global(code) {
    color: var(--text-primary);
  }
  .panels :global(.path-field) {
    flex: 1;
    min-width: 0;
    padding: 4px 8px;
    background: var(--bg-base);
    border: 1px solid var(--border);
    border-radius: 5px;
    color: var(--text-primary);
    font-family: monospace;
    font-size: var(--fs-sm);
    outline: none;
  }
  .panels :global(.path-field:focus) {
    border-color: var(--accent);
  }
  .panels :global(.toggle) {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    white-space: nowrap;
    cursor: pointer;
  }
  .panels :global(summary) {
    cursor: pointer;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .panels :global(button.small) {
    flex-shrink: 0;
    padding: 4px 10px;
    font-size: var(--fs-xs);
    white-space: nowrap;
  }
</style>
