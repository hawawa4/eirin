<script lang="ts">
  // A button of the sky's top bar; a toggle when `active` is given.
  import type { Snippet } from "svelte";

  interface Props {
    title: string;
    onclick: () => void;
    active?: boolean;
    disabled?: boolean;
    children: Snippet;
  }
  let { title, onclick, active, disabled = false, children }: Props = $props();
</script>

<button class="sky-btn" class:active aria-pressed={active} {disabled} {title} {onclick}
  >{@render children()}</button
>

<style>
  .sky-btn {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 5px 12px;
    font-size: var(--fs-xs);
    font-weight: 600;
    white-space: nowrap;
    color: var(--text-secondary);
    background: color-mix(in srgb, var(--bg-panel) 92%, transparent);
    border: 1px solid var(--border);
    border-radius: 5px;
    backdrop-filter: blur(2px);
    cursor: pointer;
  }
  .sky-btn:hover:not(.active) {
    color: var(--text-primary);
    background: var(--bg-row-hover);
  }
  .sky-btn:disabled {
    opacity: 0.45;
    cursor: default;
  }
  .sky-btn.active {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }
  @media (max-width: 1000px) {
    .sky-btn {
      padding: 5px 9px;
    }
  }
</style>
