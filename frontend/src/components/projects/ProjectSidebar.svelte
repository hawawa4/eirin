<script lang="ts">
  import type * as app from "$models/app";
  import { OpenFolder, OpenProjectInSiril } from "$app";
  import { attempt, toast } from "../../lib/toast.svelte";
  import { copyPath } from "../../lib/clipboard";
  import ActionMenu from "../ActionMenu.svelte";
  import type { ActionMenuItem } from "../../lib/shell/menu";
  import { formatShortDate } from "../../lib/projects/frames";

  interface Props {
    projects: app.Project[];
    selectedId: number | null;
    loading: boolean;
    error: string;
    projectsFolder: string;
    onselect: (p: app.Project) => void;
    oncreate: () => void;
    onretry: () => void;
    sirilAvailable?: boolean;
    /** Asks to remove a project from the list (right-click menu). */
    onremove?: (p: app.Project) => void;
    /** Entries in the stack queue (null while unknown). */
    queueCount?: number | null;
    /** The stack queue is shown. */
    queueActive?: boolean;
    onqueue?: () => void;
    /** Folder of the project being stacked, if any. */
    stackingFolder?: string | null;
  }
  let {
    projects,
    selectedId,
    loading,
    error,
    projectsFolder,
    onselect,
    oncreate,
    onretry,
    sirilAvailable = false,
    onremove,
    queueCount = null,
    queueActive = false,
    onqueue,
    stackingFolder = null,
  }: Props = $props();

  let menu = $state<{ x: number; y: number; items: ActionMenuItem[] } | null>(null);

  function openMenu(p: app.Project, x: number, y: number) {
    const items: ActionMenuItem[] = [
      { heading: p.name },
      {
        label: "Open in Siril",
        primary: true,
        disabledReason: sirilAvailable ? undefined : "Siril not found — configure it in Settings",
        run: () => {
          toast.info("Opening project in Siril…");
          void attempt(() => OpenProjectInSiril(p.folder), "Couldn't open Siril");
        },
      },
      {
        label: "Open folder",
        run: () => void attempt(() => OpenFolder(p.folder), "Couldn't open the project folder"),
      },
      { label: "Copy folder path", run: () => void copyPath(p.folder) },
    ];
    if (onremove) {
      items.push(
        { separator: true },
        { label: "Delete project…", danger: true, run: () => onremove(p) },
      );
    }
    menu = { x, y, items };
  }
</script>

<aside class="project-sidebar">
  <div class="sidebar-header">
    <span class="sidebar-title">Projects</span>
    <span title={projectsFolder ? "New project" : "Set a Projects folder in Settings first"}>
      <button
        class="btn-icon small"
        aria-label="New project"
        disabled={!projectsFolder}
        onclick={oncreate}>+</button
      >
    </span>
  </div>

  {#if onqueue}
    <button
      class="queue-btn"
      class:active={queueActive}
      aria-current={queueActive ? "true" : undefined}
      title="Objects you've shot on several recent nights, ready to become projects"
      onclick={onqueue}
    >
      <span>Stack queue</span>
      {#if queueCount}<span class="queue-count">{queueCount}</span>{/if}
    </button>
  {/if}

  {#if !projectsFolder}
    <p class="sidebar-hint">Configure a Projects folder in Settings first.</p>
  {:else if error}
    <div class="sidebar-hint error" role="alert">
      <p>Couldn't load projects: {error}</p>
      <button class="btn-secondary" onclick={onretry}>Retry</button>
    </div>
  {:else if loading && projects.length === 0}
    <p class="sidebar-hint">Loading…</p>
  {:else if projects.length === 0}
    <div class="sidebar-hint">
      <p>No projects yet.</p>
      <button class="btn-secondary" onclick={oncreate}>New project…</button>
    </div>
  {:else}
    <ul class="project-list">
      {#each projects as p (p.id)}
        <li class="project-item" class:active={selectedId === p.id}>
          <button
            class="project-item-btn"
            aria-current={selectedId === p.id ? "true" : undefined}
            onclick={() => onselect(p)}
            oncontextmenu={(e) => {
              e.preventDefault();
              openMenu(p, e.clientX, e.clientY);
            }}
          >
            <span class="project-name" title={p.name}>{p.name}</span>
            <span class="project-date">
              {formatShortDate(p.createdAt)}
              {#if stackingFolder === p.folder}
                <span class="stacking" title="Stacking now"
                  ><span class="spinner" aria-hidden="true"></span>stacking</span
                >
              {/if}
            </span>
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</aside>

{#if menu}
  <ActionMenu x={menu.x} y={menu.y} items={menu.items} onclose={() => (menu = null)} />
{/if}

<style>
  .project-sidebar {
    width: 230px;
    flex-shrink: 0;
    background: var(--bg-panel);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .sidebar-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 12px 8px;
    border-bottom: 1px solid var(--border);
    flex-shrink: 0;
  }
  .sidebar-title {
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-secondary);
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .queue-btn {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    width: 100%;
    padding: 8px 12px;
    background: none;
    border: none;
    border-left: 3px solid transparent;
    border-bottom: 1px solid var(--border);
    color: var(--text-primary);
    font: inherit;
    font-size: var(--fs-md);
    text-align: left;
    cursor: pointer;
    flex-shrink: 0;
  }
  .queue-btn:hover,
  .queue-btn.active {
    background: var(--bg-row-hover);
  }
  .queue-btn.active {
    border-left-color: var(--accent);
  }
  .queue-count {
    font-size: var(--fs-xs);
    min-width: 18px;
    padding: 0 6px;
    border-radius: 9px;
    background: var(--accent);
    color: var(--bg-base);
    text-align: center;
    font-weight: 600;
  }
  .sidebar-hint {
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    padding: 16px 12px;
    line-height: 1.5;
    margin: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
  }
  .sidebar-hint p {
    margin: 0;
  }
  .sidebar-hint.error p {
    color: var(--danger);
    word-break: break-word;
  }
  .project-list {
    list-style: none;
    margin: 0;
    padding: 4px 0;
    overflow-y: auto;
    flex: 1;
  }
  .project-item {
    border-left: 3px solid transparent;
    transition: background 0.12s;
  }
  .project-item:hover {
    background: var(--bg-row-hover);
  }
  .project-item.active {
    background: var(--bg-row-hover);
    border-left-color: var(--accent);
  }
  .project-item-btn {
    display: flex;
    flex-direction: column;
    width: 100%;
    padding: 7px 12px;
    cursor: pointer;
    background: none;
    border: none;
    text-align: left;
    color: inherit;
    font: inherit;
  }
  .project-name {
    font-size: var(--fs-md);
    color: var(--text-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .project-date {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    margin-top: 1px;
  }
  .stacking {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--accent);
  }
  .spinner {
    width: 8px;
    height: 8px;
    border: 2px solid var(--border-accent);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
