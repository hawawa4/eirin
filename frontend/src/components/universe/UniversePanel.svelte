<script lang="ts">
  import type * as app from "$models/app";
  import { formatLy } from "../../lib/universe/coords";
  import { CATEGORY_LABEL, asCategory, categoryCss } from "../../lib/universe/palette";
  import { levelFor, previewUrl } from "../../lib/images";
  import { pictureFile } from "../../lib/pictures";
  import type { Theme } from "../../lib/types";

  interface Props {
    target: app.UniverseTarget;
    theme: Theme;
    hq: boolean;
    /** The public gallery: no file names, no editing. */
    gallery?: boolean;
    /** The camera orbits this target. */
    focused: boolean;
    onclose: () => void;
    onfly: () => void;
    onshowonatlas?: (path: string) => void;
    onslideshow?: (path: string) => void;
    /** Saves the user's distance (ly; 0 forgets it). Absent: distances can't be edited. */
    onsetdistance?: (ly: number) => Promise<void>;
    /** Shows the target's pictures full size, from the i-th. */
    onview: (index: number) => void;
  }

  let {
    target,
    theme,
    hq,
    gallery = false,
    focused,
    onclose,
    onfly,
    onshowonatlas,
    onslideshow,
    onsetdistance,
    onview,
  }: Props = $props();

  const THUMB = 72;

  let category = $derived(asCategory(target.category));
  let otherNames = $derived(target.names.filter((n) => n !== target.name));

  function dateOf(p: app.UniversePicture): string {
    return p.date ? p.date.slice(0, 10) : "";
  }

  // ── Distance editor ───────────────────────────────────────────────────────
  const UNITS = [
    { label: "ly", f: 1 },
    { label: "kly", f: 1e3 },
    { label: "Mly", f: 1e6 },
  ] as const;
  let editing = $state(false);
  let value = $state("");
  let unit = $state(1);
  let saving = $state(false);
  let error = $state("");

  function startEdit() {
    const d = target.distanceLy;
    unit = d >= 1e6 ? 1e6 : d >= 1e3 ? 1e3 : 1;
    value = d > 0 ? String(Number((d / unit).toPrecision(4))) : "";
    error = "";
    editing = true;
  }

  async function save(ly: number) {
    if (!onsetdistance) return;
    saving = true;
    error = "";
    try {
      await onsetdistance(ly);
      editing = false;
    } catch (e) {
      error = String(e);
    } finally {
      saving = false;
    }
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const n = Number(value.replace(",", "."));
    if (!Number.isFinite(n) || n <= 0) {
      error = "Enter a distance above zero";
      return;
    }
    void save(n * unit);
  }

  // Close the editor when another target is selected.
  $effect(() => {
    void target.key;
    editing = false;
  });
</script>

<aside class="up" aria-label="Selected target" style:--c={categoryCss(target.category, theme)}>
  <header class="up-header">
    <div class="up-heading">
      <div class="up-title" title={target.name}>{target.name}</div>
      <div class="up-kind">
        <span class="up-dot" aria-hidden="true"></span>{CATEGORY_LABEL[category]}
      </div>
    </div>
    <button class="up-close" aria-label="Close" title="Close (Esc)" onclick={onclose}>✕</button>
  </header>

  <div class="up-body">
    <dl class="up-grid">
      <dt>Distance</dt>
      <dd>
        {#if target.distanceLy > 0}
          {formatLy(target.distanceLy)}
          {#if target.distSource === "user"}<span class="up-note">(yours)</span>{/if}
        {:else}
          <span class="up-note">unknown</span>
        {/if}
      </dd>
      {#if target.hours > 0}
        <dt>Integration</dt>
        <dd>
          {target.hours < 10 ? target.hours.toFixed(1) : Math.round(target.hours)} h{#if target.nights > 0}
            · {target.nights} night{target.nights === 1 ? "" : "s"}{/if}
        </dd>
      {/if}
      <dt>Galactic</dt>
      <dd>l {target.l.toFixed(1)}° · b {target.b.toFixed(1)}°</dd>
      {#if otherNames.length > 0}
        <dt>Also</dt>
        <dd class="up-also">{otherNames.join(", ")}</dd>
      {/if}
    </dl>

    {#if target.distanceLy <= 0}
      <p class="up-hint">
        {#if onsetdistance}
          The catalog doesn't know this object, so it stays on the sky globe. Give it a distance to
          place it.
        {:else}
          Its distance isn't known, so it stays on the sky globe.
        {/if}
      </p>
    {/if}

    {#if onsetdistance}
      {#if editing}
        <form class="up-edit" onsubmit={submit}>
          <input
            class="up-input"
            type="text"
            inputmode="decimal"
            aria-label="Distance"
            placeholder="Distance"
            bind:value
            disabled={saving}
          />
          <select class="up-unit" aria-label="Unit" bind:value={unit} disabled={saving}>
            {#each UNITS as u (u.label)}
              <option value={u.f}>{u.label}</option>
            {/each}
          </select>
          <button class="up-btn primary" type="submit" disabled={saving}>Save</button>
          <button class="up-btn" type="button" onclick={() => (editing = false)} disabled={saving}
            >Cancel</button
          >
        </form>
        {#if error}<p class="up-error" role="alert">{error}</p>{/if}
      {:else}
        <div class="up-row">
          <button class="up-link" onclick={startEdit}>
            {target.distanceLy > 0 ? "Change distance…" : "Set distance…"}
          </button>
          {#if target.distSource === "user"}
            <button class="up-link" onclick={() => save(0)} disabled={saving}>
              Use the catalog's
            </button>
          {/if}
        </div>
      {/if}
    {/if}

    <button class="up-btn primary wide" onclick={onfly} disabled={focused}>
      {focused ? "Orbiting this target" : "Fly to it"}
    </button>

    <section class="up-pics">
      <h3 class="up-pics-head">
        {target.pictures.length} picture{target.pictures.length === 1 ? "" : "s"}
      </h3>
      <ul>
        {#each target.pictures as p, i (p.path)}
          <li class="up-pic">
            <button class="up-thumb-btn" onclick={() => onview(i)} title="View full size (Enter)">
              <img
                class="up-thumb"
                src={previewUrl(pictureFile(p, hq).path, levelFor(THUMB), 0)}
                alt=""
                width={THUMB}
                height={THUMB}
                loading="lazy"
              />
            </button>
            <div class="up-pic-text">
              {#if !gallery && p.name}<span class="up-pic-name" title={p.name}>{p.name}</span>{/if}
              {#if dateOf(p)}<span class="up-pic-date">{dateOf(p)}</span>{/if}
              <span class="up-pic-actions">
                <button class="up-link" onclick={() => onview(i)}>View</button>
                {#if onslideshow}
                  <button class="up-link" onclick={() => onslideshow(p.path)}>Slideshow</button>
                {/if}
                {#if onshowonatlas && p.solved}
                  <button class="up-link" onclick={() => onshowonatlas(p.path)}>Sky Atlas</button>
                {/if}
              </span>
            </div>
          </li>
        {/each}
      </ul>
    </section>
  </div>
</aside>

<style>
  .up-thumb-btn {
    flex: none;
    padding: 0;
    border: none;
    background: none;
    border-radius: 50%;
    cursor: zoom-in;
  }
  .up-thumb-btn:hover .up-thumb,
  .up-thumb-btn:focus-visible .up-thumb {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .up {
    position: absolute;
    top: 52px;
    right: 10px;
    width: 330px;
    max-height: calc(100% - 140px);
    display: flex;
    flex-direction: column;
    background: color-mix(in srgb, var(--bg-panel) 96%, transparent);
    border: 1px solid var(--border-accent);
    border-radius: 7px;
    box-shadow: 0 6px 24px rgba(0, 0, 0, 0.4);
    backdrop-filter: blur(4px);
    overflow: hidden;
    z-index: 30;
  }
  .up-header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 6px;
    padding: 8px 8px 8px 12px;
    border-bottom: 1px solid var(--border);
  }
  .up-heading {
    min-width: 0;
  }
  .up-title {
    font-size: var(--fs-lg);
    font-weight: 600;
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .up-kind {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }
  .up-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--c);
  }
  .up-close {
    flex-shrink: 0;
    width: 26px;
    height: 26px;
    background: none;
    border: 1px solid transparent;
    border-radius: 4px;
    color: var(--text-secondary);
    cursor: pointer;
    font-size: var(--fs-md);
  }
  .up-close:hover {
    color: var(--text-primary);
    border-color: var(--border);
    background: var(--bg-row-hover);
  }
  .up-body {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 10px 12px 12px;
    overflow-y: auto;
    min-height: 0;
  }
  .up-grid {
    display: grid;
    grid-template-columns: auto 1fr;
    gap: 3px 10px;
    margin: 0;
    font-size: var(--fs-md);
  }
  .up-grid dt {
    color: var(--text-secondary);
  }
  .up-grid dd {
    margin: 0;
    color: var(--text-primary);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .up-also {
    overflow-wrap: anywhere;
  }
  .up-note {
    color: var(--text-secondary);
    font-size: var(--fs-sm);
  }
  .up-hint {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }
  .up-error {
    margin: 0;
    font-size: var(--fs-sm);
    color: var(--danger, #e06c6c);
  }
  .up-row {
    display: flex;
    gap: 12px;
  }
  .up-edit {
    display: flex;
    gap: 4px;
  }
  .up-input {
    flex: 1;
    min-width: 0;
  }
  .up-unit {
    width: 58px;
  }
  .up-btn {
    padding: 4px 8px;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-primary);
    background: var(--bg-row-hover);
    border: 1px solid var(--border);
    border-radius: 5px;
    cursor: pointer;
  }
  .up-btn.primary {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-contrast);
  }
  .up-btn.wide {
    padding: 7px 0;
    font-size: var(--fs-md);
  }
  .up-btn:disabled {
    opacity: 0.55;
    cursor: default;
  }
  .up-link {
    background: none;
    border: none;
    padding: 0;
    color: var(--accent);
    font-size: var(--fs-sm);
    cursor: pointer;
  }
  .up-link:hover {
    text-decoration: underline;
  }
  .up-pics {
    border-top: 1px solid var(--border);
    padding-top: 8px;
  }
  .up-pics-head {
    margin: 0 0 6px;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--text-secondary);
  }
  .up-pics ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .up-pic {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .up-thumb {
    width: 72px;
    height: 72px;
    flex-shrink: 0;
    object-fit: cover;
    border-radius: 50%;
    border: 1px solid var(--c);
    background: var(--bg-row-hover);
    display: block;
  }
  .up-pic-text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    font-size: var(--fs-sm);
  }
  .up-pic-name {
    color: var(--text-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .up-pic-date {
    color: var(--text-secondary);
  }
  .up-pic-actions {
    display: flex;
    gap: 10px;
  }
</style>
