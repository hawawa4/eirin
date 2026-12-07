<script lang="ts">
  import type * as app from "$models/app";
  import { DeleteProject, MarkStackQueueDone, ProjectStackQueueEntry } from "$app";
  import Modal from "../Modal.svelte";
  import { queueLabel } from "../../lib/projects/stackQueue";
  import { plural } from "../../lib/utils";
  import { toast } from "../../lib/toast.svelte";

  interface Props {
    project: app.Project;
    onclose: () => void;
    /** `folderDeleted`: the folder went too, not just the list entry. `markedDone`: its stack queue entry was marked done. */
    onremoved: (p: app.Project, folderDeleted: boolean, markedDone: boolean) => void;
  }
  let { project, onclose, onremoved }: Props = $props();

  let removing = $state(false);
  let error = $state("");
  let deleteFolder = $state(true);

  /** The stack queue entry this project came from, while it is still in the queue. */
  let queueEntry = $state<app.StackQueueRef | null>(null);
  let markDone = $state(false);
  $effect(() => {
    let cancelled = false;
    ProjectStackQueueEntry(project.id)
      .then((e) => {
        if (!cancelled) queueEntry = e;
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  });

  async function remove() {
    removing = true;
    error = "";
    try {
      await DeleteProject(project.id, deleteFolder);
    } catch (e) {
      error = String(e);
      removing = false;
      return;
    }
    let markedDone = false;
    if (queueEntry && markDone) {
      try {
        await MarkStackQueueDone(queueEntry.key);
        markedDone = true;
      } catch (e) {
        toast.error(`Deleted, but couldn't mark it done in the stack queue: ${e}`);
      }
    }
    removing = false;
    onremoved(project, deleteFolder, markedDone);
  }
</script>

<Modal
  title={deleteFolder ? `Delete “${project.name}”?` : `Remove “${project.name}” from the list?`}
  {onclose}
  busy={removing}
  danger
  width="min(500px, 92vw)"
>
  <p class="path">{project.folder}</p>
  <label class="opt">
    <input type="checkbox" bind:checked={deleteFolder} disabled={removing} />
    Also delete the project folder
  </label>
  {#if deleteFolder}
    <p>
      The folder and <strong>everything in it</strong> are deleted: frame links, copied frames, and any
      Siril outputs (stacks, processed images) you haven't saved to the library. This can't be undone.
    </p>
    <p class="safe">Your frames in the library aren't affected — the links only point at them.</p>
  {:else}
    <p>The project leaves Eirin's list; the folder stays on disk as it is.</p>
  {/if}
  {#if queueEntry}
    <label class="opt">
      <input type="checkbox" bind:checked={markDone} disabled={removing} />
      <span>
        Mark <strong>{queueLabel(queueEntry)}</strong> as done in the stack queue
        <span class="safe">(hidden for {plural(queueEntry.doneDays, "day")})</span>
      </span>
    </label>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}

  {#snippet actions()}
    <button class="btn-ghost" data-autofocus disabled={removing} onclick={onclose}>Cancel</button>
    <button class="btn-danger" disabled={removing} onclick={remove}>
      {removing ? "Removing…" : deleteFolder ? "Delete project and folder" : "Remove from list"}
    </button>
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
  }
  strong {
    color: var(--text-primary);
  }
  .path {
    font-family: monospace;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    word-break: break-all;
  }
  .error {
    color: var(--danger);
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text-primary);
    cursor: pointer;
  }
  .opt input {
    accent-color: var(--danger);
  }
  .safe {
    color: var(--text-secondary);
    font-size: var(--fs-sm);
  }
</style>
