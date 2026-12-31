<script lang="ts">
  // The Universe view: the public pictures in 3-D. You start inside the sky,
  // step outside to see a globe, then zoom out until every target sits at its
  // true distance from the Sun. The engine (three.js) lives in
  // lib/universe/renderer.ts and is loaded only when this view first opens.
  import { onMount, untrack, type ComponentProps } from "svelte";
  import { Events } from "@wailsio/runtime";
  import type * as app from "$models/app";
  import { GetUniverse, SetObjectDistance } from "$app";
  import { isModalOpen, isTypingTarget } from "../lib/keys";
  import { toast } from "../lib/toast.svelte";
  import { ui } from "../lib/uiState.svelte";
  import type { Theme } from "../lib/types";
  import { GC, SUN, dist3, formatLy } from "../lib/universe/coords";
  import { MoveKeys } from "../lib/universe/moveKeys";
  import { CATEGORY_LABEL, categoryCss, type Category } from "../lib/universe/palette";
  import { STOPS, type StopName } from "../lib/universe/zoom";
  import { DEFAULT_LAYERS, type LayerToggles } from "../lib/universe/layers/types";
  import type { Cloud } from "../lib/universe/layers/disc";
  import type { UniverseRenderer, ViewInfo } from "../lib/universe/renderer";
  import UniversePanel from "./universe/UniversePanel.svelte";
  import DistanceLadder from "./universe/DistanceLadder.svelte";
  import LayersMenu from "./universe/LayersMenu.svelte";
  import Minimap from "./universe/Minimap.svelte";
  import PictureViewer from "./universe/PictureViewer.svelte";
  import HelpPopover from "./atlas/HelpPopover.svelte";

  interface Props {
    rootPath: string;
    /** True while this view's tab is visible: rendering and keys pause otherwise. */
    active?: boolean;
    theme?: Theme;
    /** The public gallery: no file names, no editing. */
    gallery?: boolean;
    /** Opens a picture (by its primary path or id) on the Sky Atlas. */
    onshowonatlas?: (path: string) => void;
    /** Opens a picture in the Slideshow. */
    onslideshow?: (path: string) => void;
    /** Request a library scan (empty state, desktop). */
    onscan?: () => void;
  }

  let {
    rootPath,
    active = true,
    theme = "blue",
    gallery = false,
    onshowonatlas,
    onslideshow,
    onscan,
  }: Props = $props();

  // ── Data ──────────────────────────────────────────────────────────────────
  let targets = $state.raw<app.UniverseTarget[]>([]);
  let loading = $state(true);
  let loadError = $state("");
  let engineError = $state("");

  let selectedKey = $state<string | null>(null);
  let selected = $derived(targets.find((t) => t.key === selectedKey) ?? null);
  /** A target's pictures shown full size over the 3-D view. */
  let viewing = $state<{ key: string; index: number } | null>(null);
  let viewTarget = $derived(viewing ? (targets.find((t) => t.key === viewing!.key) ?? null) : null);
  let placed = $derived(targets.filter((t) => t.distanceLy > 0).length);

  // ── Engine ────────────────────────────────────────────────────────────────
  let root: HTMLDivElement;
  let canvas: HTMLCanvasElement;
  let overlayEl: HTMLDivElement;
  let topBar: HTMLDivElement;
  let bottomBar: HTMLDivElement;
  let engine = $state.raw<UniverseRenderer | null>(null);
  let galaxy = $state.raw<Cloud | null>(null);
  let info = $state.raw<ViewInfo>({
    z: STOPS.sky,
    t: 0,
    half: 0,
    stop: "sky",
    focusKey: null,
    focus: SUN,
    yaw: 0,
    away: false,
    speed: 0,
  });
  let layers = $state<LayerToggles>({ ...DEFAULT_LAYERS, ...(ui.universe?.layers ?? {}) });

  /** Pending "show this picture" request from another view, until the data is in. */
  let pendingPicture: string | null = null;

  async function startEngine() {
    try {
      const { UniverseRenderer } = await import("../lib/universe/renderer");
      const r = new UniverseRenderer(canvas, overlayEl, {
        onhover: () => {},
        oninfo: (i) => (info = i),
        onsettled: saveView,
      });
      if (ui.universe) r.setView(ui.universe);
      r.setLayers(layers);
      r.setTheme(theme);
      r.setHq(ui.highQuality);
      r.setTargets(targets);
      r.setSelected(selectedKey);
      engine = r;
      galaxy = r.galaxy;
      measure();
      r.setActive(active);
      if (pendingPicture) focusPicture(pendingPicture);
    } catch (e) {
      engineError = `The 3-D view couldn't start: ${String(e)}`;
    }
  }

  function saveView() {
    if (!engine) return;
    const v = engine.getView();
    ui.universe = { ...v, at: v.at ? [...v.at] : null, layers: { ...layers } };
  }

  // Keep the engine in step with props and state.
  // Nothing moves behind the picture viewer: stop drawing.
  $effect(() => engine?.setActive(active && !viewTarget));
  $effect(() => engine?.setTheme(theme));
  $effect(() => engine?.setHq(ui.highQuality));
  $effect(() => engine?.setSelected(selectedKey));
  $effect(() => engine?.setTargets(targets));
  $effect(() => {
    const l = { ...layers };
    untrack(() => {
      engine?.setLayers(l);
      if (engine) saveView();
    });
  });

  // ── Layout ────────────────────────────────────────────────────────────────
  function measure() {
    if (!engine || !root) return;
    const w = root.clientWidth;
    const h = root.clientHeight;
    engine.resize(w, h, window.devicePixelRatio || 1);
    const rel = (el: Element | null) => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      const o = root.getBoundingClientRect();
      return { x: r.left - o.left, y: r.top - o.top, w: r.width, h: r.height };
    };
    const reserved = [topBar, bottomBar, root.querySelector(".up"), root.querySelector(".minimap")]
      .map(rel)
      .filter((r): r is NonNullable<typeof r> => r !== null && r.w > 0);
    const top = topBar ? topBar.offsetTop + topBar.offsetHeight + 6 : 0;
    const bottom = bottomBar ? h - bottomBar.offsetTop + 6 : 0;
    const panelW = selected ? 350 : 0;
    engine.setChrome(reserved, { top, bottom, left: 6, right: 6 + panelW });
  }

  $effect(() => {
    void selected;
    void info.t;
    // After the panel or minimap appears or goes.
    requestAnimationFrame(measure);
  });

  // ── Loading ───────────────────────────────────────────────────────────────
  let loadSeq = 0;
  async function load() {
    const seq = ++loadSeq;
    if (!rootPath) {
      targets = [];
      loading = false;
      return;
    }
    try {
      const r = (await GetUniverse(rootPath)) ?? [];
      if (seq !== loadSeq) return;
      targets = r;
      loadError = "";
      if (selectedKey && !r.some((t) => t.key === selectedKey)) selectedKey = null;
      if (pendingPicture) focusPicture(pendingPicture);
    } catch (e) {
      if (seq === loadSeq) loadError = String(e);
    } finally {
      if (seq === loadSeq) loading = false;
    }
  }

  onMount(() => {
    void load();
    void startEngine();
    const ro = new ResizeObserver(() => measure());
    ro.observe(root);
    const unsubs = gallery
      ? []
      : [
          Events.On("library:updated", () => void load()),
          Events.On("library:public-changed", () => void load()),
          Events.On("universe:updated", () => void load()),
        ];
    return () => {
      ro.disconnect();
      unsubs.forEach((u) => u());
      engine?.dispose();
      engine = null;
    };
  });

  // ── Selection and navigation ──────────────────────────────────────────────
  function select(key: string | null) {
    selectedKey = key;
  }

  function fly(key: string) {
    selectedKey = key;
    engine?.focusTarget(key);
  }

  /** Shows the target of a picture (another view's "Show in 3-D"). */
  export function focusPicture(path: string) {
    const t = targets.find((x) => x.pictures.some((p) => p.path === path));
    if (!t || !engine) {
      pendingPicture = loading || !engine ? path : null;
      if (!loading && engine && !t) toast.info("This picture can't be placed in 3-D: no position");
      return;
    }
    pendingPicture = null;
    selectedKey = t.key;
    engine.focusTarget(t.key, true);
  }

  function goTo(stop: StopName) {
    engine?.goToStop(stop);
  }

  async function setDistance(ly: number) {
    if (!selected) return;
    await SetObjectDistance(selected.key, ly);
    await load();
  }

  // ── Pointer input ─────────────────────────────────────────────────────────
  // eslint-disable-next-line svelte/prefer-svelte-reactivity -- pointer bookkeeping, intentionally non-reactive
  const pointers = new Map<number, { x: number; y: number }>();
  let downAt: {
    x: number;
    y: number;
    key: string | null;
    group: string | null;
    chip: boolean;
    photo: boolean;
    /** The right button slides the view instead of turning it. */
    pan: boolean;
  } | null = null;
  let moved = false;
  let lastClick = { key: "", time: 0 };
  /** Two fingers: how far apart they are, and their middle. */
  let pinch = { d: 0, x: 0, y: 0 };

  function pinchOf() {
    const [a, b] = [...pointers.values()];
    return { d: Math.hypot(a.x - b.x, a.y - b.y), x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
  }

  /** A point of the window in the canvas's own pixels. */
  function local(x: number, y: number) {
    const r = root.getBoundingClientRect();
    return { x: x - r.left, y: y - r.top };
  }

  function hitOf(target: EventTarget | null) {
    const el = target instanceof Element ? target : null;
    const t = el?.closest<HTMLElement>("[data-key]");
    const g = el?.closest<HTMLElement>("[data-group]");
    return {
      key: t?.dataset.key ?? null,
      group: g?.dataset.group ?? null,
      chip: !!el?.closest(".uc"),
      photo: !!el?.closest(".ut-photo"),
    };
  }

  function onpointerdown(e: PointerEvent) {
    if (e.button !== 0 && e.button !== 2 && e.pointerType === "mouse") return;
    if (viewing || (e.target as Element).closest(".chrome")) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    root.setPointerCapture(e.pointerId);
    if (pointers.size === 1) {
      downAt = { x: e.clientX, y: e.clientY, ...hitOf(e.target), pan: e.button === 2 };
      moved = false;
    } else if (pointers.size === 2) {
      pinch = pinchOf();
      moved = true;
    }
  }

  function onpointermove(e: PointerEvent) {
    const p = pointers.get(e.pointerId);
    if (!p) return;
    const dx = e.clientX - p.x;
    const dy = e.clientY - p.y;
    p.x = e.clientX;
    p.y = e.clientY;
    if (pointers.size === 2) {
      const now = pinchOf();
      engine?.pan(now.x - pinch.x, now.y - pinch.y);
      if (pinch.d > 0 && now.d > 0)
        engine?.zoomBy(-Math.log10(now.d / pinch.d), local(now.x, now.y));
      pinch = now;
      return;
    }
    if (downAt && !moved && Math.hypot(e.clientX - downAt.x, e.clientY - downAt.y) < 4) return;
    moved = true;
    if (downAt?.pan) engine?.pan(dx, dy);
    else engine?.drag(dx, dy);
  }

  function onpointerup(e: PointerEvent) {
    pointers.delete(e.pointerId);
    if (pointers.size > 0) return;
    const d = downAt;
    downAt = null;
    if (!d || moved || d.pan) return;
    if (d.group) {
      engine?.openGroup(d.group as "mw" | "lg");
      return;
    }
    if (d.chip && d.key) {
      fly(d.key);
      return;
    }
    if (!d.key) {
      select(null);
      return;
    }
    const now = performance.now();
    if (lastClick.key === d.key && now - lastClick.time < DOUBLE_MS) {
      clearTimeout(viewTimer);
      fly(d.key);
      lastClick = { key: "", time: 0 };
      return;
    }
    lastClick = { key: d.key, time: now };
    // The selected target's picture opens full size, unless a second click
    // makes it a double click (fly there).
    if (d.photo && d.key === selectedKey) {
      const key = d.key;
      viewTimer = setTimeout(() => openViewer(key, 0), DOUBLE_MS);
      return;
    }
    select(d.key);
  }

  const DOUBLE_MS = 350;
  let viewTimer: ReturnType<typeof setTimeout> | undefined;

  function openViewer(key: string, index: number) {
    const t = targets.find((x) => x.key === key);
    if (!t || t.pictures.length === 0) return;
    selectedKey = key;
    viewing = { key, index };
  }

  function onwheel(e: WheelEvent) {
    if (viewing || (e.target as Element).closest(".chrome")) return;
    e.preventDefault();
    // With Shift held (warp) the browser reports the wheel as sideways.
    const d = e.deltaY || e.deltaX;
    const px = e.deltaMode === 1 ? d * 16 : e.deltaMode === 2 ? d * 400 : d;
    engine?.zoomBy(px * 0.0014, local(e.clientX, e.clientY));
  }

  // ── Keyboard ──────────────────────────────────────────────────────────────
  const keys = new MoveKeys();
  let helpOpen = $state(false);

  function steer() {
    engine?.setControls(keys.steer, keys.turn);
  }

  /** Nothing stays held while the view can't hear the key go up. */
  function letGo() {
    keys.clear();
    steer();
  }

  $effect(() => {
    if (!active || viewTarget) untrack(letGo);
  });

  function onkeyup(e: KeyboardEvent) {
    if (keys.lift(e.code, e.shiftKey)) steer();
  }

  function onkeydown(e: KeyboardEvent) {
    if (!active || !engine || isTypingTarget(e) || isModalOpen()) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (keys.press(e.code, e.shiftKey)) {
      if (!e.repeat) steer();
      e.preventDefault();
      return;
    }
    if (e.key === "Shift") {
      if (!e.repeat) steer();
      return;
    }
    const stops: Record<string, StopName> = { "1": "sky", "2": "globe", "3": "universe" };
    let handled = true;
    if (stops[e.key]) goTo(stops[e.key]);
    else if (e.key === "+" || e.key === "=") engine.zoomBy(-0.25);
    else if (e.key === "-" || e.key === "_") engine.zoomBy(0.25);
    else if (e.key === "q" || e.key === "Q") ui.highQuality = !ui.highQuality;
    else if (e.key === "?") helpOpen = !helpOpen;
    else if (e.key === "Enter" && selectedKey) openViewer(selectedKey, 0);
    else if (e.key === "Escape") {
      if (helpOpen) helpOpen = false;
      else if (engine.focused) engine.unfocus();
      else if (selectedKey) select(null);
      else handled = false;
    } else handled = false;
    if (handled) e.preventDefault();
  }

  const STOP_BUTTONS: { stop: StopName; label: string; key: string; hint: string }[] = [
    { stop: "sky", label: "Sky", key: "1", hint: "Inside the sky, at the Sun" },
    { stop: "globe", label: "Globe", key: "2", hint: "Outside the sky globe" },
    { stop: "universe", label: "Universe", key: "3", hint: "Every target at its true distance" },
  ];

  const HELP_CONTROLS: [string, string][] = [
    ["W A S D", "Fly forward, left, back, right"],
    ["R  /  F", "Fly up / down"],
    ["Shift", "Warp while flying: faster and faster"],
    ["Drag, arrow keys", "Look around"],
    ["Right-drag", "Slide the view"],
    ["Scroll", "Zoom at pointer; flying speed follows"],
    ["+  /  −", "Zoom in / out"],
    ["Click", "Details of a target"],
    ["Double-click", "Fly to a target"],
    ["1  2  3", "Back to Sky, Globe, Universe"],
    ["Enter", "Picture of the selected target"],
    ["Q", "High quality on / off"],
    ["Esc", "Let go of the target, then close its details"],
  ];
  let helpLegend = $derived<ComponentProps<typeof HelpPopover>["legend"]>(
    (Object.keys(CATEGORY_LABEL) as Category[]).map((c) => ({
      color: categoryCss(c, theme),
      label: CATEGORY_LABEL[c],
      shape: "ring" as const,
    })),
  );

  // The map helps from a few thousand light years up; and at any scale once
  // the user is flying about in the Milky Way.
  let showMinimap = $derived(
    info.t > 0.9 &&
      info.half < 900_000 &&
      (info.half > 1_500 || info.away) &&
      dist3(info.focus, GC) < 100_000 + info.half,
  );
  /** Where the camera is and how fast it goes. */
  let readout = $derived.by(() => {
    const out = [`${formatLy(info.half * 2)} across`];
    const d = dist3(info.focus, SUN);
    if (info.away) out.push(d < 1 ? "at the Sun" : `${formatLy(d)} from the Sun`);
    if (info.speed > 0) out.push(`${formatLy(info.speed)}/s`);
    return out.join(" · ");
  });
</script>

<svelte:window {onkeydown} {onkeyup} onblur={letGo} />

<div
  class="universe"
  bind:this={root}
  role="application"
  aria-label="Universe: your targets in 3-D"
  {onpointerdown}
  {onpointermove}
  {onpointerup}
  onpointercancel={onpointerup}
  {onwheel}
  oncontextmenu={(e) => e.preventDefault()}
>
  <canvas bind:this={canvas} class="u-canvas"></canvas>
  <div class="u-overlay" bind:this={overlayEl}></div>
  <div class="u-reticle" class:on={info.speed > 0} aria-hidden="true"></div>

  {#if engineError}
    <div class="u-status" role="alert">
      <p class="u-status-title">{engineError}</p>
      <p class="u-status-sub">The view needs WebGL.</p>
    </div>
  {:else if loading}
    <div class="u-status" role="status"><p class="u-status-sub">Loading your targets…</p></div>
  {:else if loadError}
    <div class="u-status" role="alert">
      <p class="u-status-title">Couldn't load the targets</p>
      <p class="u-status-sub">{loadError}</p>
      <button class="ctl-btn chrome" onclick={() => void load()}>Retry</button>
    </div>
  {:else if targets.length === 0}
    <div class="u-status chrome" role="note">
      <p class="u-status-title">No pictures to place yet</p>
      {#if !gallery}
        <p class="u-status-sub">
          Mark finished pictures as public in the Library (<kbd>P</kbd>) to see them here.
        </p>
        {#if onscan}<button class="ctl-btn" onclick={onscan}>Scan the library</button>{/if}
      {/if}
    </div>
  {/if}

  <div class="u-top chrome" bind:this={topBar}>
    <div class="u-stops" role="group" aria-label="Go to">
      {#each STOP_BUTTONS as b (b.stop)}
        <button
          class="ctl-btn"
          class:active={info.stop === b.stop}
          title="{b.hint} ({b.key})"
          onclick={() => goTo(b.stop)}>{b.label}</button
        >
      {/each}
    </div>
    <span class="u-readout" aria-live="off">
      {#if info.t > 0.5}
        {readout}
      {:else if info.z <= 0}
        The sky from the Sun
      {:else}
        Sky globe
      {/if}
      · {placed} of {targets.length} target{targets.length === 1 ? "" : "s"} placed
    </span>
    <span class="u-spacer"></span>
    <button
      class="ctl-btn"
      class:active={ui.highQuality}
      aria-pressed={ui.highQuality}
      title="High quality: show the processed FITS instead of the image export (Q)"
      onclick={() => (ui.highQuality = !ui.highQuality)}>HQ</button
    >
    <LayersMenu {layers} onchange={(l) => (layers = l)} />
    <HelpPopover
      bind:open={helpOpen}
      view="Universe"
      controls={HELP_CONTROLS}
      legend={helpLegend}
      note="Rings are your targets: the more hours, the bigger."
    />
  </div>

  {#if selected}
    <div class="chrome">
      <UniversePanel
        target={selected}
        {theme}
        hq={ui.highQuality}
        {gallery}
        focused={info.focusKey === selected.key}
        onclose={() => select(null)}
        onfly={() => selected && fly(selected.key)}
        {onshowonatlas}
        {onslideshow}
        onsetdistance={gallery ? undefined : setDistance}
        onview={(i) => selected && openViewer(selected.key, i)}
      />
    </div>
  {/if}

  <div class="u-bottom chrome" bind:this={bottomBar}>
    {#if showMinimap && galaxy}
      <div class="u-minimap">
        <Minimap
          {galaxy}
          focus={info.focus}
          half={info.half}
          yaw={info.yaw}
          {targets}
          {theme}
          onfly={(p) => engine?.flyTo(p)}
        />
      </div>
    {/if}
    <DistanceLadder
      {targets}
      half={info.half}
      t={info.t}
      {theme}
      selected={selectedKey}
      onzoom={(h) => engine?.zoomToHalf(h)}
      onpick={fly}
    />
    <div class="u-credits">
      Sky data: <a href="https://github.com/ofrohn/d3-celestial" target="_blank" rel="noreferrer"
        >d3-celestial</a
      >
      (BSD-3) · distances: SIMBAD and the literature · Milky Way: schematic, arms after Reid et al. 2019
    </div>
  </div>
  {#if viewTarget && viewing}
    <div class="chrome">
      <PictureViewer
        title={viewTarget.name}
        pictures={viewTarget.pictures}
        start={viewing.index}
        {gallery}
        onclose={() => (viewing = null)}
      />
    </div>
  {/if}
</div>

<style>
  .universe {
    flex: 1;
    position: relative;
    overflow: hidden;
    background: #03040a;
    touch-action: none;
    user-select: none;
    cursor: grab;
  }
  .universe:active {
    cursor: grabbing;
  }
  .u-canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    display: block;
  }
  .u-overlay {
    position: absolute;
    inset: 0;
    pointer-events: none;
    overflow: hidden;
    font-size: 14px;
  }

  /* The point the camera flies and turns around, while moving. */
  .u-reticle {
    position: absolute;
    left: 50%;
    top: 50%;
    width: 22px;
    height: 22px;
    margin: -11px 0 0 -11px;
    border: 1px solid rgba(200, 220, 255, 0.55);
    border-radius: 50%;
    opacity: 0;
    transition: opacity 0.35s;
    pointer-events: none;
  }
  .u-reticle::after {
    content: "";
    position: absolute;
    inset: 9px;
    border-radius: 50%;
    background: rgba(200, 220, 255, 0.8);
  }
  .u-reticle.on {
    opacity: 1;
  }

  /* Targets (built by lib/universe/overlay.ts). */
  .u-overlay :global(.ut) {
    position: absolute;
    left: 0;
    top: 0;
    width: 0;
    height: 0;
    pointer-events: none;
  }
  .u-overlay :global(.ut-ring) {
    position: absolute;
    transform: translate(-50%, -50%);
    border: 1.6px solid var(--c);
    border-radius: 50%;
    box-shadow: 0 0 6px color-mix(in srgb, var(--c) 60%, transparent);
    pointer-events: auto;
    cursor: pointer;
  }
  .u-overlay :global(.ut.selected .ut-ring) {
    border-width: 2.4px;
    box-shadow:
      0 0 0 2px rgba(0, 0, 0, 0.55),
      0 0 12px var(--c);
  }
  .u-overlay :global(.ut-photo) {
    position: absolute;
    left: 0;
    top: 0;
    border-radius: 50%;
    overflow: hidden;
    border: 1.5px solid var(--c);
    background: rgba(0, 0, 0, 0.6);
    pointer-events: auto;
    cursor: pointer;
  }
  .u-overlay :global(.ut-photo img) {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
    opacity: 0;
    transition: opacity 0.25s;
  }
  .u-overlay :global(.ut-photo.loaded img) {
    opacity: 1;
  }
  .u-overlay :global(.ut.selected .ut-photo) {
    cursor: zoom-in;
  }
  .u-overlay :global(.ut-photo.callout) {
    box-shadow: 0 4px 18px rgba(0, 0, 0, 0.7);
  }
  .u-overlay :global(.ut-label) {
    position: absolute;
    left: 0;
    top: 0;
    padding: 1px 6px;
    line-height: 18px;
    white-space: nowrap;
    color: color-mix(in srgb, var(--c) 45%, white);
    text-shadow:
      0 0 3px #000,
      0 0 2px #000;
    pointer-events: auto;
    cursor: pointer;
  }
  .u-overlay :global(.ut.selected .ut-label) {
    font-weight: 600;
    color: #fff;
  }
  .u-overlay :global(.ut-dist) {
    opacity: 0.7;
  }
  .u-overlay :global(.ug) {
    position: absolute;
    left: 0;
    top: 0;
    padding-left: 16px;
    margin-top: -10px;
    line-height: 20px;
    white-space: nowrap;
    color: #e8eeff;
    text-shadow: 0 0 3px #000;
    pointer-events: auto;
    cursor: pointer;
  }
  .u-overlay :global(.ug::before) {
    content: "";
    position: absolute;
    left: -7px;
    top: 2px;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    border: 1.6px solid #e8eeff;
  }
  .u-overlay :global(.uc) {
    position: absolute;
    left: 0;
    top: 0;
    height: 26px;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    white-space: nowrap;
    font-size: var(--fs-sm);
    color: var(--text-primary);
    background: color-mix(in srgb, var(--bg-panel) 88%, transparent);
    border: 1px solid var(--border);
    border-radius: 13px;
    pointer-events: auto;
    cursor: pointer;
  }
  .u-overlay :global(.uc:hover) {
    border-color: var(--accent);
  }
  .u-overlay :global(.uc-arrow) {
    display: inline-block;
    color: var(--accent);
  }
  .u-overlay :global(.utag) {
    position: absolute;
    left: 0;
    top: 0;
    margin: -9px 0 0 4px;
    font-size: var(--fs-sm);
    line-height: 18px;
    white-space: nowrap;
    color: #9fb0d8;
    text-shadow: 0 0 3px #000;
  }

  /* Chrome. */
  .u-top {
    position: absolute;
    top: 8px;
    left: 10px;
    right: 10px;
    display: flex;
    align-items: center;
    gap: 10px;
    z-index: 40;
    pointer-events: none;
  }
  .u-top > :global(*) {
    pointer-events: auto;
  }
  .u-stops {
    display: flex;
  }
  .u-stops :global(.ctl-btn) {
    border-radius: 0;
  }
  .u-stops :global(.ctl-btn):first-child {
    border-radius: 5px 0 0 5px;
  }
  .u-stops :global(.ctl-btn):last-child {
    border-radius: 0 5px 5px 0;
  }
  .u-stops :global(.ctl-btn + .ctl-btn) {
    border-left: none;
  }
  .u-readout {
    font-size: var(--fs-md);
    color: var(--text-secondary);
    text-shadow: 0 0 3px #000;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .u-spacer {
    flex: 1;
  }
  .universe :global(.ctl-btn) {
    padding: 6px 14px;
    font-size: var(--fs-md);
    font-weight: 600;
    color: var(--text-secondary);
    background: color-mix(in srgb, var(--bg-panel) 92%, transparent);
    border: 1px solid var(--border);
    border-radius: 5px;
    backdrop-filter: blur(2px);
    cursor: pointer;
  }
  .universe :global(.ctl-btn:hover:not(.active)) {
    color: var(--text-primary);
    border-color: var(--accent);
  }
  .universe :global(.ctl-btn.active) {
    color: var(--accent-contrast);
    background: var(--accent);
    border-color: var(--accent);
  }

  .u-bottom {
    position: absolute;
    left: 10px;
    right: 10px;
    bottom: 6px;
    z-index: 35;
    padding: 4px 8px 3px;
    background: color-mix(in srgb, var(--bg-panel) 80%, transparent);
    border: 1px solid var(--border);
    border-radius: 6px;
    backdrop-filter: blur(3px);
  }
  .u-minimap {
    position: absolute;
    right: 0;
    bottom: calc(100% + 8px);
  }
  .u-credits {
    font-size: var(--fs-xs);
    color: var(--text-secondary);
    opacity: 0.7;
    padding: 0 4px 2px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .u-credits a {
    color: inherit;
  }

  .u-status {
    position: absolute;
    top: 50%;
    left: 50%;
    transform: translate(-50%, -50%);
    max-width: 420px;
    padding: 16px 20px;
    text-align: center;
    background: color-mix(in srgb, var(--bg-panel) 92%, transparent);
    border: 1px solid var(--border);
    border-radius: 8px;
    z-index: 45;
  }
  .u-status-title {
    margin: 0 0 6px;
    font-size: var(--fs-md);
    font-weight: 600;
    color: var(--text-primary);
  }
  .u-status-sub {
    margin: 0 0 8px;
    font-size: var(--fs-sm);
    color: var(--text-secondary);
  }
</style>
