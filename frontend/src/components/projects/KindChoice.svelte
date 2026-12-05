<script lang="ts">
  import type { ProjectKind } from "../../lib/projects/frames";

  interface Props {
    kind: ProjectKind;
  }
  let { kind = $bindable() }: Props = $props();
</script>

<fieldset class="kind">
  <legend>Project type</legend>
  <label class="opt" class:active={kind === "standard"}>
    <input type="radio" name="projectKind" value="standard" bind:group={kind} />
    <span class="txt">
      <span class="name">Standard</span>
      <span class="hint"
        >Stack lights (and existing stacks) into one picture, then process it in Siril.</span
      >
    </span>
  </label>
  <label class="opt" class:active={kind === "nightly"}>
    <input type="radio" name="projectKind" value="nightly" bind:group={kind} />
    <span class="txt">
      <span class="name">Per-night stacking</span>
      <span class="hint"
        >Lights are grouped by night, telescope and filter, and each night is stacked on its own
        into the library, so its subs can be deleted.</span
      >
    </span>
  </label>
</fieldset>

<style>
  .kind {
    border: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  legend {
    font-size: var(--fs-sm);
    color: var(--text-secondary);
    margin-bottom: 4px;
    padding: 0;
  }
  .opt {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    padding: 7px 9px;
    border: 1px solid var(--border);
    border-radius: 4px;
    cursor: pointer;
  }
  .opt.active {
    border-color: var(--accent);
  }
  .opt input {
    accent-color: var(--accent);
    margin-top: 2px;
    cursor: pointer;
  }
  .txt {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .name {
    font-size: var(--fs-md);
    color: var(--text-primary);
  }
  .hint {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    line-height: 1.4;
  }
</style>
