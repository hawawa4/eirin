<script lang="ts">
  // Shows or hides one picture on the sky.
  interface Props {
    shown: boolean;
    name: string;
    onclick: () => void;
  }
  let { shown, name, onclick }: Props = $props();
</script>

<button
  class="eye"
  class:off={!shown}
  aria-pressed={shown}
  title={shown ? "Hide" : "Show"}
  aria-label="{shown ? 'Hide' : 'Show'} {name}"
  {onclick}
>
  <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
    <path d="M2 12s3.6-6.5 10-6.5S22 12 22 12s-3.6 6.5-10 6.5S2 12 2 12z" />
    <circle cx="12" cy="12" r="2.8" />
    {#if !shown}<path d="M4 20 20 4" />{/if}
  </svg>
</button>

<style>
  .eye {
    flex-shrink: 0;
    width: 28px;
    height: 28px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: none;
    border: 1px solid transparent;
    border-radius: 4px;
    color: var(--text-primary);
    cursor: pointer;
  }
  .eye.off {
    color: var(--text-dim);
  }
  .eye:hover {
    border-color: var(--border);
    background: var(--bg-row-hover);
  }
  svg {
    fill: none;
    stroke: currentColor;
    stroke-width: 1.8;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
</style>
