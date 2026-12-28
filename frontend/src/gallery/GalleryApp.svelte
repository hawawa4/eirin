<script lang="ts">
  import { onMount, tick, untrack } from "svelte";
  import { Events } from "@wailsio/runtime";
  import type * as app from "$models/app";
  import SkyAtlas from "../components/SkyAtlas.svelte";
  import SlideshowView from "../components/SlideshowView.svelte";
  import UniverseView from "../components/UniverseView.svelte";
  import { exitImmersive, immersive } from "../lib/shell/immersive.svelte";
  import { loadPrefs, usePrefsLocally } from "../lib/prefs";
  import { hasBoth } from "../lib/pictures";
  import { loadUiState, ui } from "../lib/uiState.svelte";
  import { getGallery } from "./api";
  import { describeImage } from "./describe";
  import { hashFor, parseHash, type Route } from "./route";
  import type { GalleryInfo, GalleryView } from "./types";
  import GalleryHeader from "./GalleryHeader.svelte";
  import GalleryGrid from "./GalleryGrid.svelte";
  import Lightbox from "./Lightbox.svelte";

  // The gallery is read-only and shared: nothing a visitor changes is saved
  // anywhere but their own browser.
  usePrefsLocally(true);
  void loadPrefs().then((p) => loadUiState(p.uiState));

  let info = $state<GalleryInfo | null>(null);
  let loadError = $state("");

  let route = $state<Route>(parseHash(location.hash));
  let view = $derived<GalleryView>(route.view ?? info?.view ?? "grid");
  /** Views stay mounted (hidden) once visited, so they keep their state. */
  let visited = $state<Partial<Record<GalleryView, boolean>>>({});
  $effect(() => {
    visited[view] = true;
  });

  let skyAtlas = $state<{ focusFrame: (nasPath: string) => void } | null>(null);
  let slideshow = $state<{ showPicture: (path: string) => void } | null>(null);

  // ── Loading ───────────────────────────────────────────────────────────────
  async function load() {
    try {
      info = await getGallery();
      loadError = "";
    } catch (e) {
      loadError = String(e);
    }
  }

  onMount(() => {
    void load();
    // The server emits this when it has loaded a newer library snapshot.
    return Events.On("library:updated", () => void load());
  });

  $effect(() => {
    if (!info) return;
    document.title = info.title;
    if (info.theme === "blue") document.documentElement.removeAttribute("data-theme");
    else document.documentElement.setAttribute("data-theme", info.theme);
  });

  // ── Navigation ────────────────────────────────────────────────────────────
  function onHashChange() {
    route = parseHash(location.hash);
  }

  function go(next: GalleryView) {
    if (next === view && !route.image) return;
    location.hash = hashFor(next);
  }

  function openImage(path: string) {
    location.hash = hashFor("grid", path);
  }

  /** Closing leaves the picture's link out of the history rather than adding to it. */
  function closeImage() {
    history.replaceState(null, "", hashFor("grid"));
    route = parseHash(location.hash);
  }

  async function showOnSky(path: string) {
    location.hash = hashFor("atlas");
    await tick();
    skyAtlas?.focusFrame(path);
  }

  async function showInSlideshow(path: string) {
    location.hash = hashFor("slideshow");
    await tick();
    slideshow?.showPicture(path);
  }

  // Fullscreen belongs to the view that asked for it (slideshow / atlas tour).
  $effect(() => {
    void view;
    untrack(exitImmersive);
  });

  // ── Lookups ───────────────────────────────────────────────────────────────
  let byPath = $derived(
    new Map((info?.images ?? []).concat(info?.sky ?? []).map((i) => [i.path, i])),
  );

  let visibleImages = $derived(info?.images ?? []);
  let hasSky = $derived((info?.sky.length ?? 0) > 0);
  /** Some picture has both files, so the high quality switch changes something. */
  let hasChoice = $derived(visibleImages.some(hasBoth));
  let openIndex = $derived(
    route.image ? visibleImages.findIndex((i) => i.path === route.image) : -1,
  );

  function describe(frame: app.LibraryFrame) {
    const img = byPath.get(frame.nasPath);
    return img ? describeImage(img) : { title: frame.object, rows: [] };
  }
</script>

<svelte:window onhashchange={onHashChange} />

<div class="layout">
  {#if info && !immersive.on}
    <GalleryHeader
      {info}
      {view}
      {hasSky}
      onnavigate={go}
      {hasChoice}
      highQuality={ui.highQuality}
      onhighquality={(v) => (ui.highQuality = v)}
    />
  {/if}

  <main class="views">
    {#if !info}
      <div class="status" role={loadError ? "alert" : "status"}>
        {#if loadError}
          <p class="status-title">The gallery couldn't be loaded</p>
          <p class="status-detail">{loadError}</p>
          <button class="status-btn" onclick={load}>Try again</button>
        {:else}
          <div class="spinner" aria-hidden="true"></div>
          <p class="status-title">Loading…</p>
        {/if}
      </div>
    {:else if !info.loaded}
      <div class="status" role="status">
        <div class="spinner" aria-hidden="true"></div>
        <p class="status-title">The gallery is being prepared</p>
        <p class="status-detail">It will appear here as soon as it's ready.</p>
      </div>
    {:else}
      <div class="view" class:hidden={view !== "grid"}>
        <GalleryGrid {info} images={visibleImages} onopen={openImage} />
      </div>

      {#if visited.atlas}
        <div class="view" class:hidden={view !== "atlas"}>
          <SkyAtlas
            bind:this={skyAtlas}
            rootPath="gallery"
            active={view === "atlas"}
            theme={info.theme}
            gallery
          />
        </div>
      {/if}

      {#if visited.universe}
        <div class="view" class:hidden={view !== "universe"}>
          <UniverseView
            rootPath="gallery"
            active={view === "universe"}
            theme={info.theme}
            gallery
            onshowonatlas={hasSky ? showOnSky : undefined}
            onslideshow={showInSlideshow}
          />
        </div>
      {/if}

      {#if visited.slideshow}
        <div class="view" class:hidden={view !== "slideshow"}>
          <SlideshowView
            bind:this={slideshow}
            rootPath="gallery"
            active={view === "slideshow"}
            gallery
            {describe}
            onshowonatlas={hasSky ? showOnSky : undefined}
          />
        </div>
      {/if}
    {/if}
  </main>
</div>

{#if info && openIndex >= 0}
  <Lightbox
    images={visibleImages}
    index={openIndex}
    {hasSky}
    onclose={closeImage}
    onselect={openImage}
    onshowonsky={showOnSky}
  />
{/if}

<style>
  /* The app's own styles fix the page to the window; mobile browsers' toolbars
     make 100vh taller than what's visible, so use the dynamic height. */
  .layout {
    display: flex;
    flex-direction: column;
    height: 100vh;
    height: 100dvh;
  }

  .views {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    overflow: hidden;
  }

  .view {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0;
    overflow: hidden;
  }
  .view.hidden {
    display: none;
  }

  .status {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 24px;
    text-align: center;
  }
  .status-title {
    font-size: var(--fs-xl);
    font-weight: 500;
  }
  .status-detail {
    color: var(--text-secondary);
    max-width: 420px;
    user-select: text;
  }
  .status-btn {
    margin-top: 6px;
    padding: 7px 18px;
    border-radius: 6px;
    border: 1px solid var(--accent);
    background: var(--accent);
    color: var(--accent-contrast);
    font: inherit;
    cursor: pointer;
  }
  .spinner {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    border: 2px solid var(--border-accent);
    border-top-color: var(--accent);
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .spinner {
      animation-duration: 3s;
    }
  }
</style>
