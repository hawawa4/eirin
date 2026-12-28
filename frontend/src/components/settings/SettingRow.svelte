<script lang="ts">
  // One setting: what it is on the left, its value and actions on the right,
  // and anything longer (results, details) underneath.
  import type { Snippet } from "svelte";

  interface Props {
    label: string;
    /** One short line under the label, only when the label isn't enough. */
    hint?: string;
    /** Next to the label (a status dot, a version). */
    status?: Snippet;
    children?: Snippet;
    below?: Snippet;
  }
  let { label, hint, status, children, below }: Props = $props();
</script>

<div class="row">
  <div class="main">
    <div class="text">
      <div class="label">
        <span>{label}</span>
        {@render status?.()}
      </div>
      {#if hint}<p class="hint">{hint}</p>{/if}
    </div>
    <div class="control">{@render children?.()}</div>
  </div>
  {#if below}<div class="below">{@render below()}</div>{/if}
</div>

<style>
  .row {
    padding: 10px 14px;
  }
  /* Rows of a group are separated by hairlines. */
  .row:not(:first-child) {
    border-top: 1px solid var(--border);
  }
  .main {
    display: flex;
    align-items: center;
    gap: 16px;
    min-height: 28px;
  }
  .text {
    flex: 0 0 250px;
    min-width: 0;
  }
  .label {
    display: flex;
    align-items: baseline;
    gap: 8px;
    font-size: var(--fs-md);
    color: var(--text-primary);
  }
  .hint {
    margin: 1px 0 0;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
  .control {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 6px;
  }
  .below {
    margin-top: 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .below:not(:has(*)) {
    display: none;
  }
</style>
