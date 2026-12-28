<script lang="ts">
  import InfoTip from "../InfoTip.svelte";
  import Modal from "../Modal.svelte";

  interface Props {
    count: number;
    sourceFolder: string;
    onconfirm: () => void;
    oncancel: () => void;
  }
  let { count, sourceFolder, onconfirm, oncancel }: Props = $props();
</script>

<Modal title="Delete files from the source?" onclose={oncancel} danger width="min(500px, 92vw)">
  <p>
    {count.toLocaleString()}
    {count === 1 ? "file is" : "files are"} copied to the library, then deleted from
  </p>
  <p class="path">{sourceFolder}</p>
  <p>
    Each file is deleted <strong>only after</strong> its library copy is verified identical. This
    includes files the library already had.
    <InfoTip
      text="Same size and full SHA-256 checksum. Files that can't be verified stay on the device and are listed at the end."
    />
  </p>

  {#snippet actions()}
    <button class="btn-ghost" data-autofocus onclick={oncancel}>Cancel</button>
    <button class="btn-danger" onclick={onconfirm}>Import &amp; delete</button>
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
    color: var(--text-primary);
  }
  .path {
    font-family: monospace;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    word-break: break-all;
  }
  strong {
    color: var(--text-primary);
  }
</style>
