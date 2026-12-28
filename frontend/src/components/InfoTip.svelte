<script lang="ts">
  // A small (i) that explains something on hover or focus. Explanations go
  // here instead of on the page; what the user must act on doesn't.
  interface Props {
    text: string;
  }
  let { text }: Props = $props();

  const GAP = 6;
  const MARGIN = 8;

  let button: HTMLButtonElement;
  let tip: HTMLDivElement;

  // A popover, so neither a dialog's edge nor its scrolling clips it.
  function show() {
    if (tip.matches(":popover-open")) return;
    tip.showPopover();
    const b = button.getBoundingClientRect();
    const t = tip.getBoundingClientRect();
    const left = b.left + b.width / 2 - t.width / 2;
    const below = b.bottom + GAP;
    tip.style.left = `${Math.max(MARGIN, Math.min(left, window.innerWidth - t.width - MARGIN))}px`;
    tip.style.top = `${below + t.height + MARGIN > window.innerHeight ? b.top - GAP - t.height : below}px`;
  }

  function hide() {
    if (tip?.matches(":popover-open")) tip.hidePopover();
  }

  // Inside a label, a click must not tick its checkbox.
  function onclick(e: MouseEvent) {
    e.preventDefault();
    show();
  }
</script>

<button
  bind:this={button}
  type="button"
  class="info"
  data-infotip
  aria-label={text}
  {onclick}
  onpointerenter={show}
  onpointerleave={hide}
  onfocus={show}
  onblur={hide}>i</button
>
<div bind:this={tip} class="tip" popover="manual" aria-hidden="true">{text}</div>

<style>
  .info {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 15px;
    height: 15px;
    padding: 0;
    vertical-align: middle;
    background: none;
    border: 1px solid var(--text-dim);
    border-radius: 50%;
    color: var(--text-secondary);
    font:
      italic 600 10px/1 Georgia,
      serif;
    text-transform: none;
    letter-spacing: 0;
    cursor: help;
  }
  .info:hover,
  .info:focus-visible {
    border-color: var(--accent);
    color: var(--accent);
    outline: none;
  }
  .tip {
    position: fixed;
    inset: auto;
    margin: 0;
    width: max-content;
    max-width: 300px;
    padding: 7px 10px;
    background: var(--bg-panel);
    border: 1px solid var(--border-accent);
    border-radius: 6px;
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.4);
    color: var(--text-primary);
    font-size: var(--fs-sm);
    font-weight: 400;
    font-style: normal;
    line-height: 1.4;
    text-align: left;
    text-transform: none;
    letter-spacing: 0;
    white-space: pre-line;
    pointer-events: none;
  }
</style>
