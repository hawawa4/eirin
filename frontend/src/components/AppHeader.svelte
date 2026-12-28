<script lang="ts">
  import type { AppMode, Theme } from "../lib/types";
  import ModeSelector from "./ModeSelector.svelte";
  import StackingIndicator from "./StackingIndicator.svelte";
  import { settingsNav } from "../lib/shell/settingsNav.svelte";
  import { pendingUpdateLabel } from "../lib/shell/updates.svelte";
  import AnalysisIndicator from "./AnalysisIndicator.svelte";
  import { MODES } from "../lib/shell/modes";

  interface Props {
    rootFolder: string;
    appMode: AppMode;
    theme: Theme;
    onmodechange: (mode: AppMode) => void;
    onthemechange: (theme: Theme) => void;
    /** Opens a project; also shows the running stack's project (desktop). */
    onopenproject?: (projectId: number) => void;
    /** Show the background analysis pill (desktop). */
    showAnalysis?: boolean;
  }

  let {
    rootFolder,
    appMode,
    theme,
    onmodechange,
    onthemechange,
    onopenproject,
    showAnalysis = false,
  }: Props = $props();

  // Swatch colours are each theme's own accent, so they can't come from the
  // (current-theme) CSS tokens.
  const THEMES: { id: Theme; color: string; title: string }[] = [
    { id: "blue", color: "#7c9ef5", title: "Blue theme" },
    { id: "red", color: "#e07060", title: "Red (night) theme" },
    { id: "grey", color: "#9ba4b8", title: "Grey theme" },
  ];

  const settingsHint = MODES.find((m) => m.value === "settings")?.hint ?? "";

  // A waiting update turns the cog into an (i) that opens where it's installed.
  let updateLabel = $derived(pendingUpdateLabel());

  function openSettings() {
    if (updateLabel) settingsNav.tab = "app";
    onmodechange("settings");
  }
</script>

<header>
  <span class="logo"><img src="/eirin-logo.png" alt="" />Eirin</span>

  <div class="mode-area">
    <ModeSelector mode={appMode} {onmodechange} {rootFolder} />
  </div>

  <div class="header-right">
    {#if showAnalysis}
      <AnalysisIndicator
        onopen={() => {
          settingsNav.tab = "library";
          onmodechange("settings");
        }}
      />
    {/if}
    {#if onopenproject}
      <StackingIndicator onopen={onopenproject} />
    {/if}
    <div class="theme-toggle" role="group" aria-label="Theme">
      {#each THEMES as t (t.id)}
        <button
          class="theme-btn"
          class:active={theme === t.id}
          style="--dot-color: {t.color}"
          onclick={() => onthemechange(t.id)}
          title={t.title}
          aria-label={t.title}
          aria-pressed={theme === t.id}
        >
          <span class="theme-dot" aria-hidden="true"></span>
        </button>
      {/each}
    </div>
    <button
      class="settings-btn"
      class:active={appMode === "settings"}
      class:update={updateLabel}
      aria-current={appMode === "settings" ? "page" : undefined}
      onclick={openSettings}
      title={updateLabel || `Settings — ${settingsHint}`}
      aria-label={updateLabel ? `Settings: ${updateLabel}` : "Settings"}
    >
      {#if updateLabel}
        <span class="update-icon" aria-hidden="true">i</span>
      {:else}
        <span aria-hidden="true">⚙</span>
      {/if}
    </button>
  </div>
</header>

<style>
  header {
    display: flex;
    align-items: center;
    padding: 0 20px;
    height: 52px;
    background: var(--bg-panel);
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
    -webkit-app-region: drag;
    gap: 16px;
  }

  .logo {
    font-size: var(--fs-lg);
    font-weight: 600;
    color: var(--accent);
    letter-spacing: 0.05em;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .logo img {
    width: 28px;
    height: 28px;
  }

  .mode-area {
    flex: 1;
    display: flex;
    justify-content: center;
    min-width: 0;
    -webkit-app-region: no-drag;
  }

  .header-right {
    flex-shrink: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    -webkit-app-region: no-drag;
  }

  .settings-btn {
    width: 30px;
    height: 30px;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 0;
    border-radius: 6px;
    border: 1px solid var(--border);
    background: var(--bg-base);
    color: var(--text-secondary);
    font-size: var(--fs-lg);
    line-height: 1;
    cursor: pointer;
    transition:
      background 0.15s,
      color 0.15s;
  }
  .settings-btn:hover {
    color: var(--text-primary);
    background: var(--bg-row-hover);
  }
  .settings-btn.update {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 18%, var(--bg-base));
    color: var(--accent);
  }
  .settings-btn.update:not(.active):hover {
    background: color-mix(in srgb, var(--accent) 32%, var(--bg-base));
  }
  .update-icon {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 17px;
    height: 17px;
    border: 1.5px solid currentColor;
    border-radius: 50%;
    font:
      italic 700 12px/1 Georgia,
      serif;
  }
  .settings-btn.active {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }

  .theme-toggle {
    display: flex;
    gap: 2px;
    align-items: center;
  }

  /* 22px hit target around a 13px swatch. */
  .theme-btn {
    width: 22px;
    height: 22px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: transparent;
    border: none;
    border-radius: 50%;
    padding: 0;
    cursor: pointer;
  }

  .theme-dot {
    width: 13px;
    height: 13px;
    border-radius: 50%;
    background: var(--dot-color);
    border: 2px solid transparent;
    opacity: 0.55;
    transition:
      opacity 0.15s,
      border-color 0.15s,
      transform 0.15s;
  }

  .theme-btn:hover .theme-dot {
    opacity: 0.9;
    transform: scale(1.2);
  }

  .theme-btn.active .theme-dot {
    border-color: var(--text-primary);
    opacity: 1;
  }
</style>
