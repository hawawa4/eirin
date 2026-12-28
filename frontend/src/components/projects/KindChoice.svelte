<script lang="ts">
  import InfoTip from "../InfoTip.svelte";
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
      <InfoTip text="Lights, and existing stacks, become one picture." />
    </span>
  </label>
  <label class="opt" class:active={kind === "nightly"}>
    <input type="radio" name="projectKind" value="nightly" bind:group={kind} />
    <span class="txt">
      <span class="name">Per-night stacking</span>
      <InfoTip
        text="Each night is stacked on its own into the library, so its subs can be deleted."
      />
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
    align-items: center;
    gap: 8px;
  }
  .name {
    font-size: var(--fs-md);
    color: var(--text-primary);
  }
</style>
