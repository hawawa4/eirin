<script lang="ts">
  // Coding agents (Claude Code, Codex, …) working with Eirin over MCP: on or
  // off, what they may do, and how to connect each.
  import { onMount } from "svelte";
  import { GetMCPStatus, ResetMCPToken, SetMCP, SetUpClaudeCode } from "$app";
  import type * as app from "$models/app";
  import { copyText } from "../../lib/clipboard";
  import { attempt, toast } from "../../lib/toast.svelte";
  import SettingGroup from "./SettingGroup.svelte";
  import SettingRow from "./SettingRow.svelte";

  const LEVELS = [
    { value: "read", label: "Look only", title: "Search the library, projects and stack queue" },
    {
      value: "write",
      label: "Make changes",
      title: "Also reject, publish, rename, import, and create and stack projects",
    },
    { value: "delete", label: "Also delete", title: "Also delete files and projects for good" },
  ];

  let status = $state<app.MCPStatus | null>(null);
  let busy = $state(false);

  onMount(() => void run(GetMCPStatus, "Couldn't read the agent settings"));

  async function run(f: () => Promise<app.MCPStatus>, error: string): Promise<boolean> {
    busy = true;
    const s = await attempt(f, error);
    if (s) status = s;
    busy = false;
    return !!s;
  }

  const set = (enabled: boolean, access: string) =>
    run(() => SetMCP(enabled, access), "Couldn't change agent access");

  async function toggle(e: Event) {
    const box = e.currentTarget as HTMLInputElement;
    await set(box.checked, status?.access ?? "read");
    box.checked = status?.enabled ?? false;
  }

  async function replaceToken() {
    if (await run(ResetMCPToken, "Couldn't replace the token")) toast.success("Token replaced");
  }

  async function setUp() {
    busy = true;
    try {
      await SetUpClaudeCode();
      toast.success("Eirin added to Claude Code. Start a new session to use it.");
    } catch (e) {
      toast.error(`Couldn't set up Claude Code: ${String(e)}`);
    } finally {
      busy = false;
    }
  }
</script>

<SettingGroup title="Agent access">
  <SettingRow
    label="MCP server"
    hint="Coding agents on this computer can work with Eirin while it is open"
  >
    {#if status?.running}<span class="value end mono">{status.url}</span>{/if}
    <label class="toggle">
      <input
        type="checkbox"
        checked={status?.enabled ?? false}
        onchange={toggle}
        disabled={!status || busy}
      />
      On
    </label>
    {#snippet below()}
      {#if status?.enabled && status.error}
        <p class="error" role="alert">Not running: {status.error}</p>
      {/if}
    {/snippet}
  </SettingRow>
  {#if status?.enabled}
    <SettingRow label="Agents may">
      <div class="levels" role="group" aria-label="Agents may">
        {#each LEVELS as l (l.value)}
          <button
            class="tool-btn"
            class:active={status.access === l.value}
            aria-pressed={status.access === l.value}
            title={l.title}
            disabled={busy}
            onclick={() => set(true, l.value)}>{l.label}</button
          >
        {/each}
      </div>
    </SettingRow>
    <SettingRow label="Access token" hint="After replacing it, set up your agents again">
      <button class="btn-ghost small" onclick={replaceToken} disabled={busy}>Replace</button>
    </SettingRow>
  {/if}
</SettingGroup>

{#if status?.enabled}
  <SettingGroup title="Set up">
    {#each status.clients ?? [] as c (c.id)}
      <SettingRow label={c.name}>
        <button class="btn-ghost small" onclick={() => copyText(c.snippet)}>Copy</button>
        {#if c.canSetUp}
          <button class="btn-primary small" onclick={setUp} disabled={busy || !status.running}>
            Set up
          </button>
        {/if}
        {#snippet below()}
          <details>
            <summary>{c.where}</summary>
            <pre>{c.snippet}</pre>
          </details>
        {/snippet}
      </SettingRow>
    {/each}
  </SettingGroup>
{/if}

<style>
  .levels {
    display: flex;
    gap: 4px;
  }
  .levels button {
    font-size: var(--fs-sm);
    padding: 4px 12px;
  }
  pre {
    margin: 6px 0 0;
    padding: 8px 10px;
    font-family: monospace;
    font-size: var(--fs-xs);
    line-height: 1.5;
    white-space: pre-wrap;
    word-break: break-all;
    color: var(--text-primary);
    background: var(--bg-base);
    border-radius: 5px;
    user-select: text;
  }
</style>
