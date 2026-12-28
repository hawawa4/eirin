<script lang="ts">
  import {
    CheckGraXpert,
    CheckNativeStacker,
    CheckSiril,
    SelectGraXpertExecutable,
    SelectNativeStackerExecutable,
    SelectSirilExecutable,
    SetGraXpertPath,
    SetNativeStackerPath,
    SetSirilPath,
  } from "$app";
  import type { SirilInfo } from "../../lib/types";
  import ProgramRow from "./ProgramRow.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import StackerCheck from "./StackerCheck.svelte";

  interface Props {
    onsirilchange: (info: SirilInfo) => void;
  }
  let { onsirilchange }: Props = $props();

  let stackerCheck = $state<StackerCheck>();
</script>

<SettingGroup title="Programs Eirin runs">
  <ProgramRow
    name="Siril"
    hint="Measures, plate-solves and stacks"
    defaultNames={["siril"]}
    check={CheckSiril}
    save={SetSirilPath}
    pick={SelectSirilExecutable}
    version={(i) => i.version}
    onchecked={onsirilchange}
  />
  <ProgramRow
    name="Eirin stacker"
    hint="Stacks on the GPU; comes with Eirin"
    defaultNames={["eirin-stack", "eirin-stack.exe"]}
    check={CheckNativeStacker}
    save={SetNativeStackerPath}
    pick={SelectNativeStackerExecutable}
    onchecked={(i) => (i.available ? void stackerCheck?.run() : stackerCheck?.clear())}
  >
    {#snippet details()}<StackerCheck bind:this={stackerCheck} />{/snippet}
  </ProgramRow>
  <ProgramRow
    name="GraXpert"
    hint="Optional, for Siril stacks. Run it once by hand first: it downloads its AI model."
    defaultNames={["graxpert", "GraXpert"]}
    check={CheckGraXpert}
    save={SetGraXpertPath}
    pick={SelectGraXpertExecutable}
  />
</SettingGroup>
