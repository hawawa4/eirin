<script lang="ts">
  import {
    RunAutoAnalysisNow,
    SelectProjectsFolder,
    SetAutoAnalysis,
    SetProjectsFolder,
  } from "$app";
  import {
    autoAnalysisState,
    describeAutoAnalysis,
    syncAutoAnalysisStatus,
  } from "../../lib/analysis/autoAnalysis.svelte";
  import { openFolder } from "../../lib/shell/fileActions";
  import { toast } from "../../lib/toast.svelte";
  import { formatDate } from "../../lib/utils";
  import Modal from "../Modal.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";

  interface Props {
    rootFolder: string;
    projectsFolder: string;
    indexRunning: boolean;
    onselectfolder: () => void;
    /** Non-forced scan: picks up new/changed files only. */
    onscan: () => void;
    /** Forced scan: re-reads every file. */
    onrescanall: () => void;
    onprojectsfolderset: (path: string) => void;
  }
  let {
    rootFolder,
    projectsFolder,
    indexRunning,
    onselectfolder,
    onscan,
    onrescanall,
    onprojectsfolderset,
  }: Props = $props();

  let confirmRescan = $state(false);
  let analysis = $derived(autoAnalysisState.status);

  async function selectProjects() {
    let path: string;
    try {
      path = await SelectProjectsFolder();
    } catch (e) {
      toast.error(`Couldn't open the folder picker: ${String(e)}`);
      return;
    }
    if (!path) return;
    try {
      await SetProjectsFolder(path);
    } catch (e) {
      toast.error(`Couldn't set the projects folder: ${String(e)}`);
      return;
    }
    onprojectsfolderset(path);
    toast.success("Projects folder updated");
  }

  async function toggleAnalysis(e: Event) {
    const on = (e.currentTarget as HTMLInputElement).checked;
    try {
      await SetAutoAnalysis(on);
    } catch (err) {
      toast.error(`Couldn't change background analysis: ${String(err)}`);
    }
    await syncAutoAnalysisStatus();
  }

  async function analyzeNow() {
    try {
      await RunAutoAnalysisNow();
    } catch (err) {
      toast.error(`Couldn't start the analysis: ${String(err)}`);
    }
  }
</script>

{#snippet folder(path: string, onselect: () => void)}
  <span class="value mono" title={path}>{path || "Not set"}</span>
  {#if path}
    <button class="btn-ghost small" onclick={() => openFolder(path)}>Open</button>
  {/if}
  <button class="small {path ? 'btn-ghost' : 'btn-primary'}" onclick={onselect}>
    {path ? "Change…" : "Select…"}
  </button>
{/snippet}

<SettingGroup title="Folders">
  <SettingRow label="Library" hint="All your frames, usually on the NAS">
    {@render folder(rootFolder, onselectfolder)}
  </SettingRow>
  <SettingRow label="Projects" hint="Local; links to the library's frames">
    {@render folder(projectsFolder, selectProjects)}
  </SettingRow>
</SettingGroup>

<SettingGroup title="Keeping it up to date">
  {#if rootFolder}
    <SettingRow label="Files" hint="Imports are added by themselves">
      <button
        class="btn-ghost small"
        onclick={() => (confirmRescan = true)}
        disabled={indexRunning}
        title="Read every file's header again. Only needed if the library looks wrong."
      >
        Re-read all…
      </button>
      <button class="btn-primary small" onclick={() => onscan()} disabled={indexRunning}>
        {indexRunning ? "Scanning…" : "Scan for new files"}
      </button>
    </SettingRow>
  {/if}
  <SettingRow label="Background analysis" hint="Stars, FWHM and position of new frames">
    {#if analysis?.enabled}
      <span class="value end" class:error={!!analysis.error && analysis.phase === "idle"}>
        {describeAutoAnalysis(analysis)}{analysis.phase === "idle" && analysis.lastRun
          ? `, checked ${formatDate(analysis.lastRun)}`
          : ""}
      </span>
      <button class="btn-ghost small" onclick={analyzeNow} disabled={analysis.phase !== "idle"}>
        Check now
      </button>
    {/if}
    <label class="toggle">
      <input
        type="checkbox"
        checked={analysis?.enabled ?? true}
        onchange={toggleAnalysis}
        disabled={!analysis}
      />
      On
    </label>
  </SettingRow>
</SettingGroup>

{#if confirmRescan}
  <Modal title="Re-read all files?" onclose={() => (confirmRescan = false)}>
    <p>
      This reads the header of every file in the library again, which can take a long time on a NAS.
      Plate solves are kept, and you can cancel it at any time.
    </p>
    {#snippet actions()}
      <button class="btn-ghost" data-autofocus onclick={() => (confirmRescan = false)}>
        Cancel
      </button>
      <button
        class="btn-primary"
        onclick={() => {
          confirmRescan = false;
          onrescanall();
        }}>Re-read all files</button
      >
    {/snippet}
  </Modal>
{/if}
