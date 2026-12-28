<script lang="ts">
  // What Eirin offers to other programs: the snapshot the public gallery (the
  // server build) reads, and the local read-only API.
  import { onMount } from "svelte";
  import { GetSnapshotStatus, PublishSnapshot } from "$app";
  import type * as app from "$models/app";
  import type { AppInfo } from "../../lib/types";
  import { copyText } from "../../lib/clipboard";
  import { savePref } from "../../lib/prefs";
  import { formatDate } from "../../lib/utils";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";

  interface Props {
    appInfo: AppInfo;
  }
  let { appInfo }: Props = $props();

  const PREF_SNAPSHOT_ENABLED = "snapshot_enabled";

  // Routes registered in internal/app/server.go.
  const ENDPOINTS: { path: string; desc: string }[] = [
    { path: "/api/status", desc: "server status and library folder" },
    { path: "/api/frames", desc: "every frame in the library" },
    { path: "/api/image?path=<file>", desc: "a PNG or TIFF from the library" },
  ];

  let status = $state<app.SnapshotStatus | null>(null);
  let publishing = $state(false);

  onMount(() => void refresh());

  async function refresh() {
    try {
      status = await GetSnapshotStatus();
    } catch {
      /* keep the last known status */
    }
  }

  async function publishNow() {
    publishing = true;
    try {
      await PublishSnapshot();
    } catch {
      /* the error is in the refreshed status */
    } finally {
      publishing = false;
      await refresh();
    }
  }

  function toggle(e: Event) {
    const on = (e.currentTarget as HTMLInputElement).checked;
    savePref(PREF_SNAPSHOT_ENABLED, String(on));
    if (status) status.enabled = on;
    if (on) void publishNow();
  }
</script>

<SettingGroup title="Public gallery">
  <SettingRow label="Publish for the server" hint="Only images marked ★ Public are shown">
    <label class="toggle">
      <input
        type="checkbox"
        checked={status?.enabled ?? false}
        onchange={toggle}
        disabled={!status}
      />
      On
    </label>
  </SettingRow>
  {#if status?.enabled}
    <SettingRow label="Published copy" hint="Updated after changes and when Eirin closes">
      <span class="value end" title={status.path}>
        {status.lastPublished ? formatDate(status.lastPublished) : "Not yet this session"}
      </span>
      <button class="btn-ghost small" onclick={() => copyText(status!.path, "Path copied")}>
        Copy path
      </button>
      <button class="btn-ghost small" onclick={publishNow} disabled={publishing}>
        {publishing ? "Publishing…" : "Publish now"}
      </button>
      {#snippet below()}
        {#if status?.lastError}
          <p class="error" role="alert">Last publish failed: {status.lastError}</p>
        {/if}
      {/snippet}
    </SettingRow>
  {/if}
</SettingGroup>

<SettingGroup title="For scripts">
  <SettingRow label="Local API" hint="Read-only, on this computer">
    <span class="value mono">{appInfo.serverUrl}</span>
    <button
      class="btn-ghost small"
      onclick={() => copyText(appInfo.serverUrl, "URL copied")}
      disabled={!appInfo.serverUrl}>Copy URL</button
    >
    {#snippet below()}
      <details>
        <summary>Endpoints and port</summary>
        <ul>
          {#each ENDPOINTS as ep (ep.path)}
            <li><code>GET {ep.path}</code> {ep.desc}</li>
          {/each}
          <li>
            Port {appInfo.serverPort} ({appInfo.portSource}). Start Eirin with
            <code>EIRIN_PORT</code>
            set to use another.
          </li>
        </ul>
      </details>
    {/snippet}
  </SettingRow>
</SettingGroup>

<style>
  ul {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: var(--fs-xs);
    color: var(--text-secondary);
  }
</style>
