<script lang="ts">
  import type { Snippet } from "svelte";

  interface Props {
    title: string;
    children: Snippet;
  }
  let { title, children }: Props = $props();
</script>

<section>
  <h2>{title}</h2>
  <div class="rows">{@render children()}</div>
</section>

<style>
  h2 {
    margin: 0 0 6px;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-secondary);
  }
  .rows {
    background: var(--bg-panel);
    border: 1px solid var(--border);
    border-radius: 8px;
  }
</style>
