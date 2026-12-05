<script lang="ts">
  import type * as app from "$models/app";
  import { RevealPath, OpenWithSiril } from "$app";
  import { attempt, toast } from "../../lib/toast.svelte";
  import { formatBytes } from "../../lib/utils";
  import { copyPath } from "../../lib/clipboard";
  import ActionMenu from "../ActionMenu.svelte";
  import type { ActionMenuItem } from "../../lib/shell/menu";

  interface Props {
    folder: string;
    files: app.ProjectOutputFile[];
    /** First poll finished (success or failure). */
    loaded: boolean;
    error: string;
    onsave: () => void;
    sirilAvailable?: boolean;
  }
  let { folder, files, loaded, error, onsave, sirilAvailable = false }: Props = $props();

  let menu = $state<{ x: number; y: number; items: ActionMenuItem[] } | null>(null);

  function reveal(path: string) {
    void attempt(() => RevealPath(path), "Couldn't show the file");
  }

  function openInSiril(f: app.ProjectOutputFile) {
    toast.info("Opening in Siril…");
    void attempt(() => OpenWithSiril(f.path), "Couldn't open the file in Siril");
  }

  function openMenu(f: app.ProjectOutputFile, x: number, y: number) {
    menu = {
      x,
      y,
      items: [
        { heading: f.name },
        {
          label: "Open with Siril",
          primary: true,
          disabledReason: sirilAvailable ? undefined : "Siril not found — configure it in Settings",
          run: () => openInSiril(f),
        },
        { label: "Show in folder", run: () => reveal(f.path) },
        { label: "Copy path", run: () => void copyPath(f.path) },
        { separator: true },
        { label: "Save outputs to library…", run: onsave },
      ],
    };
  }
</script>

<section class="outputs">
  <div class="outputs-hdr">
    <span class="title">Stacked files</span>
    {#if loaded && !error}<span class="count">{files.length}</span>{/if}
    <span class="pulse-dot" title="Watching the project folder for new files"></span>
    <span class="spacer"></span>
    {#if files.length > 0}
      <button
        class="btn-secondary small"
        onclick={onsave}
        title="Copy processed results from the project folder into your library"
        >Save outputs to library…</button
      >
    {/if}
  </div>

  <div class="body">
    {#if error && files.length === 0}
      <p class="hint error" role="alert">Couldn't read the project folder: {error}</p>
    {:else if !loaded}
      <p class="hint">Checking for output files…</p>
    {:else if files.length === 0}
      <p class="hint">
        No stacked files yet. Use <strong>Stack…</strong> above, or process the frames in Siril and
        save the results in <code>{folder}</code>: they appear here automatically.
      </p>
    {:else}
      {#if error}<p class="hint error">Couldn't refresh: {error}</p>{/if}
      <table class="file-table">
        <thead>
          <tr>
            <th>Filename</th>
            <th class="col-size">Size</th>
            <th class="col-date">Modified</th>
            <th class="col-act"></th>
          </tr>
        </thead>
        <tbody>
          {#each files as f (f.path)}
            <tr
              oncontextmenu={(e) => {
                e.preventDefault();
                openMenu(f, e.clientX, e.clientY);
              }}
            >
              <td class="mono-cell">
                <button
                  class="file-link"
                  title="Show in folder · right-click for more"
                  onclick={() => reveal(f.path)}>{f.name}</button
                >
              </td>
              <td class="col-size dim-cell">{formatBytes(f.size)}</td>
              <td class="col-date dim-cell">{f.modTime.slice(0, 10)}</td>
              <td class="col-act">
                <button
                  class="btn-secondary tiny"
                  disabled={!sirilAvailable}
                  title={sirilAvailable
                    ? "Open just this image in Siril"
                    : "Siril not found — configure it in Settings"}
                  onclick={() => openInSiril(f)}>Open in Siril</button
                >
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </div>
</section>

{#if menu}
  <ActionMenu x={menu.x} y={menu.y} items={menu.items} onclose={() => (menu = null)} />
{/if}

<style>
  .outputs-hdr {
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
  .pulse-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--accent);
    animation: pulse 2.5s ease-in-out infinite;
    flex-shrink: 0;
  }
  @keyframes pulse {
    0%,
    100% {
      opacity: 0.3;
    }
    50% {
      opacity: 0.9;
    }
  }

  .body {
    padding: 10px 24px 16px;
  }
  .hint {
    font-size: var(--fs-md);
    color: var(--text-secondary);
    margin: 0;
    line-height: 1.5;
  }
  .hint.error {
    color: var(--danger);
    margin-bottom: 8px;
  }
  .hint code {
    font-family: monospace;
    color: var(--text-primary);
    font-size: var(--fs-sm);
    word-break: break-all;
  }

  .file-table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--fs-md);
    border: 1px solid var(--border);
  }
  .file-table th {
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
  .file-table td {
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    color: var(--text-primary);
  }
  .mono-cell {
    font-family: monospace;
    word-break: break-all;
  }
  .file-link {
    background: none;
    border: none;
    padding: 0;
    font: inherit;
    color: var(--text-primary);
    cursor: pointer;
    text-align: left;
  }
  .file-link:hover {
    color: var(--accent);
    text-decoration: underline;
  }
  .dim-cell {
    color: var(--text-secondary);
    font-size: var(--fs-sm);
  }
  .col-size {
    text-align: right;
    width: 90px;
  }
  .col-date {
    width: 110px;
    font-variant-numeric: tabular-nums;
  }
  .col-act {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }
  .tiny {
    font-size: var(--fs-xs);
    padding: 2px 8px;
    margin-right: 0;
  }
</style>
