<script lang="ts">
  import { onMount, untrack, type ComponentProps } from "svelte";
  import { Events } from "@wailsio/runtime";
  import type * as app from "$models/app";
  import { GetAtlasIndex, GetAtlasFrameSizes, GetCatalog } from "$app";
  import { toast } from "../lib/toast.svelte";
  import { isModalOpen, isTypingTarget } from "../lib/keys";
  import { fromTangent, unproject } from "../lib/atlas/projection";
  import { SkyCamera } from "../lib/atlas/camera.svelte";
  import { frameExtentDeg, imageInView, polygonOnScreen } from "../lib/atlas/footprint";
  import { fitView, type FitTarget } from "../lib/atlas/fit";
  import { drawScene } from "../lib/atlas/draw";
  import {
    frameShape,
    framesAt,
    framesCovering,
    framesNeedingSize,
    type AtlasScene,
  } from "../lib/atlas/scene";
  import { ShownPictures } from "../lib/atlas/shownPictures.svelte";
  import { SizeQueue } from "../lib/atlas/sizeQueue";
  import { Reel } from "../lib/reel.svelte";
  import { immersive, exitImmersive, toggleImmersive } from "../lib/shell/immersive.svelte";
  import { skyLayers } from "../lib/atlas/skyLayers.svelte";
  import { atlasPalette, paletteCssVars } from "../lib/atlas/palette";
  import type { Theme } from "../lib/types";
  import { PreviewCache, type PreviewTarget } from "../lib/atlas/previews";
  import { DeepZoom, type DeepTarget } from "../lib/atlas/deepZoom";
  import { LEVELS, NATIVE, levelFor } from "../lib/images";
  import { pictureFile } from "../lib/pictures";
  import {
    atlasEntryFor,
    buildObjectGroups,
    isFinalImage,
    objectKey,
    topFrame,
    type ObjectGroup,
  } from "../lib/atlas/objects";
  import { NO_FIX, effectiveRotation, type OrientationFix } from "../lib/atlas/orientation";
  import ObjectBrowser from "./atlas/ObjectBrowser.svelte";
  import AtlasPanel from "./atlas/AtlasPanel.svelte";
  import AtlasTooltip from "./atlas/AtlasTooltip.svelte";
  import AtlasStatus from "./atlas/AtlasStatus.svelte";
  import { ui } from "../lib/uiState.svelte";
  import { formatDuration, telescopeLabel } from "../lib/slideshow/frameInfo";
  import ActionMenu from "./ActionMenu.svelte";
  import { fileMenuItems, type ActionMenuItem } from "../lib/shell/menu";
  import HelpPopover from "./atlas/HelpPopover.svelte";
  import SkyBar from "./atlas/SkyBar.svelte";
  import SkyButton from "./atlas/SkyButton.svelte";
  import SkyZoom from "./atlas/SkyZoom.svelte";
  import ReelControls from "./ReelControls.svelte";

  interface Props {
    rootPath: string;
    onframeopen?: (nasPath: string) => void;
    /** True while this view's tab is visible. Keyboard shortcuts and rendering pause otherwise. */
    active?: boolean;
    /** Request a library (re)scan/index — offered when nothing is indexed yet. */
    onscan?: () => void;
    /** App theme; the sky is drawn in a matching palette. */
    theme?: Theme;
    /** Desktop app: fullscreen is the native window rather than the browser's. */
    desktopMode?: boolean;
    /** The public gallery: no file names, and nothing points at the library. */
    gallery?: boolean;
    /** A library scan is running (the empty state says so instead of offering one). */
    scanning?: boolean;
    scanProgress?: { done: number; total: number } | null;
    /** Open the Library filtered to an object (desktop). */
    onshowobject?: (object: string) => void;
    /** Called once, when the first load has finished and is drawn on screen. */
    onready?: () => void;
    /** Opens the Universe view on a picture's target. */
    onshowin3d?: (nasPath: string) => void;
    /** Switch to another tab (empty-state shortcuts). */
    onnavigate?: (mode: "import" | "library" | "projects" | "coverage") => void;
  }

  let {
    rootPath,
    onframeopen,
    active = true,
    onscan,
    theme = "blue",
    desktopMode = false,
    gallery = false,
    scanning = false,
    scanProgress = null,
    onnavigate,
    onshowobject,
    onready,
    onshowin3d,
  }: Props = $props();

  let palette = $derived(atlasPalette(theme));

  // ── Canvas & camera ───────────────────────────────────────────────────────
  let canvas: HTMLCanvasElement;
  let ctx: CanvasRenderingContext2D | null = null;
  let container: HTMLElement;
  let dpr = $state(1);
  const cam = new SkyCamera();
  let vp = $derived(cam.vp);

  // ── Data ──────────────────────────────────────────────────────────────────
  let index = $state.raw<app.AtlasIndexEntry[]>([]);
  let catalog = $state.raw<app.CatalogObject[]>([]);
  let loading = $state(true);
  let loadError = $state("");

  // Only final (processed) images are shown, each picture once: the backend
  // sends one entry per picture, carrying both its files (high quality or not).
  let visibleIndex = $derived(index.filter(isFinalImage));
  /** Nothing to draw: the controls are hidden and the status card explains why. */
  let hasFinals = $derived(!loading && !loadError && visibleIndex.length > 0);
  let objectGroups = $derived(buildObjectGroups(visibleIndex));

  let helpOpen = $state(false);
  /** Height the top bar takes beyond its first row, when its buttons wrap. */
  let barExtra = $state(0);

  $effect(() => {
    if (active) skyLayers.load();
  });

  // ── Tour ──────────────────────────────────────────────────────────────────
  // Steps through the final images (or every visible frame when there are
  // none), panning the camera to each in turn.
  let touring = $state(false);
  let controlsVisible = $state(true);
  let tourFrames = $derived.by(() => {
    return [...visibleIndex].sort(
      (a, b) =>
        objectKey(a).localeCompare(objectKey(b), undefined, { numeric: true }) ||
        a.name.localeCompare(b.name, undefined, { numeric: true }),
    );
  });
  const reel = new Reel<app.AtlasIndexEntry>(() => tourFrames);
  /** Pan duration between tour stops. */
  const TOUR_PAN_MS = 2200;

  // ── Shown pictures and the one with its details open ──────────────────────
  const shown = new ShownPictures();
  let visibleByPath = $derived(new Map(visibleIndex.map((e) => [e.nasPath, e])));
  let shownEntries = $derived(
    shown.paths
      .map((p) => visibleByPath.get(p))
      .filter((e): e is app.AtlasIndexEntry => e !== undefined),
  );
  let panelEntry = $derived((shown.selected && visibleByPath.get(shown.selected)) || null);
  let activeObject = $derived(panelEntry ? objectKey(panelEntry) : null);
  let everythingShown = $derived(
    visibleIndex.length > 1 && shownEntries.length === visibleIndex.length,
  );
  let panelShown = $derived(panelEntry !== null && !touring);

  /** The clicked spot of the sky; null: the middle of the picture with its details open. */
  let spot = $state.raw<{ ra: number; dec: number } | null>(null);
  /** The pictures at that spot, which the panel offers to choose from. */
  let here = $derived.by(() => {
    void cacheVersion; // sizes arriving
    if (!panelEntry) return [];
    const f = fixes;
    const sky = {
      frames: visibleIndex,
      size: (p: string) => sizeQueue.get(p),
      rotation: (e: app.AtlasIndexEntry) => effectiveRotation(e, f[e.nasPath]),
    };
    if (spot) {
      const at = framesCovering(sky, spot.ra, spot.dec);
      if (at.includes(panelEntry)) return at;
    }
    const at = framesCovering(sky, panelEntry.ra, panelEntry.dec);
    return at.includes(panelEntry) ? at : [panelEntry];
  });

  /** The pictures under the pointer, topmost first. */
  let hovered = $state.raw<app.AtlasIndexEntry[]>([]);
  let hoverX = $state(0);
  let hoverY = $state(0);
  /** The picture pointed at in the panel. */
  let pointed = $state.raw<string | null>(null);
  let focus = $state.raw<{ ra: number; dec: number } | null>(null);
  let fixes = $state.raw<Record<string, OrientationFix>>({});

  // ── Lazy caches (non-reactive; cacheVersion drives redraws) ───────────────
  let cacheVersion = $state(0);
  const sizeQueue = new SizeQueue(
    (paths) => GetAtlasFrameSizes(paths),
    () => cacheVersion++,
  );
  const previews = new PreviewCache(
    () => cacheVersion++,
    (entry, err) => toast.error(`Couldn't load preview for ${entry.name}: ${String(err)}`),
    () => ui.highQuality,
  );
  const deepZoom = new DeepZoom(() => cacheVersion++);
  let sizesBusy = $derived(cacheVersion >= 0 ? sizeQueue.busy : 0);
  let previewsBusy = $derived(cacheVersion >= 0 ? previews.loadingCount : 0);

  let scene = $derived.by<AtlasScene>(() => {
    const f = fixes;
    return {
      vp,
      frames: visibleIndex,
      shown: shownEntries,
      outlines: ui.atlasOutlines,
      hovered: new Set(shown.shownByClick(hovered.map((e) => e.nasPath))),
      pointed: panelShown ? pointed : null,
      catalog,
      showLabels: skyLayers.showLabels,
      figures: skyLayers.figures,
      milkyWay: skyLayers.milkyWay,
      palette,
      focus,
      size: (p) => sizeQueue.get(p),
      preview: (p) => previews.get(p),
      previewLoading: (p) => previews.isLoading(p),
      tiles: (p) => deepZoom.get(p),
      rotation: (e) => effectiveRotation(e, f[e.nasPath]),
    };
  });

  // ── Rendering ─────────────────────────────────────────────────────────────
  let redrawPending = false;
  function scheduleRedraw() {
    if (redrawPending) return;
    redrawPending = true;
    requestAnimationFrame(() => {
      redrawPending = false;
      if (!ctx) return;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      drawScene(ctx, scene);
    });
  }

  $effect(() => {
    void scene;
    void cacheVersion;
    void dpr;
    if (active) scheduleRedraw();
  });

  // ── Preview resolution ────────────────────────────────────────────────────
  /**
   * What each shown picture needs: the preview level matching its
   * longest side on screen (sharper as the user zooms in), on-screen frames
   * nearest the centre first. Off-screen frames keep a small level. Past the
   * largest level a very large picture gets tiles over it.
   */
  function syncPreviews() {
    const deep: DeepTarget[] = [];
    const ranked = shownEntries.map((entry) => {
      const shape = frameShape(scene, entry);
      if (shape?.kind !== "poly" || !polygonOnScreen(shape.pts, vp, 0)) {
        return { entry, level: 512, rank: Infinity };
      }
      const [tl, tr, , bl] = shape.pts;
      const side = Math.max(
        Math.hypot(tr[0] - tl[0], tr[1] - tl[1]),
        Math.hypot(bl[0] - tl[0], bl[1] - tl[1]),
      );
      return {
        entry,
        level: levelFor(side, dpr),
        rank: Math.hypot(shape.cx - vp.w / 2, shape.cy - vp.h / 2),
      };
    });
    ranked.sort((a, b) => a.rank - b.rank);
    const targets = ranked.map(({ entry, level }): PreviewTarget => {
      const size = sizeQueue.get(entry.nasPath);
      if (level !== NATIVE || !size) return { entry, level };
      const file = pictureFile(entry, ui.highQuality).path || entry.nasPath;
      deep.push({
        frame: entry.nasPath,
        file,
        view: imageInView(vp, entry, size, scene.rotation(entry)),
        width: ((size.width * entry.pixelScale) / 3600) * vp.ppd * dpr,
      });
      return {
        entry,
        level: deepZoom.untiled(entry.nasPath, file) ? NATIVE : LEVELS[LEVELS.length - 1],
      };
    });
    syncedPpd = vp.ppd;
    lastSync = performance.now();
    previews.sync(targets);
    deepZoom.sync(deep);
  }

  // Previews follow what is shown at once, and the camera once its zoom settles;
  // while it only pans, now and then, so tiles keep coming in.
  const SETTLE_MS = 150;
  let syncedPpd = 0;
  let lastSync = 0;
  let previewTimer: ReturnType<typeof setTimeout> | null = null;
  let syncedShown: app.AtlasIndexEntry[] | null = null;
  $effect(() => {
    void vp;
    void dpr;
    void cacheVersion; // frame sizes arriving change footprints
    const now = shownEntries;
    if (previewTimer) clearTimeout(previewTimer);
    if (now !== syncedShown) {
      syncedShown = now;
      untrack(syncPreviews);
      return;
    }
    if (!active) return;
    const wait = vp.ppd === syncedPpd ? lastSync + SETTLE_MS - performance.now() : SETTLE_MS;
    previewTimer = setTimeout(syncPreviews, Math.max(0, wait));
  });

  // The high quality switch: each picture swaps to its other file once that has loaded.
  let syncedHq = ui.highQuality;
  $effect(() => {
    const hq = ui.highQuality;
    if (hq === syncedHq) return;
    syncedHq = hq;
    untrack(() => {
      previews.refile();
      syncPreviews();
    });
  });

  // Frame sizes for footprints: fetched for frames in view once the camera settles.
  let lazyTimer: ReturnType<typeof setTimeout> | null = null;
  $effect(() => {
    // Depend on the camera and filter only (not on `scene`, which also changes on hover).
    void vp;
    void visibleIndex;
    void fixes;
    const tourTarget = touring ? reel.current?.nasPath : undefined;
    if (!active) return;
    if (lazyTimer) clearTimeout(lazyTimer);
    lazyTimer = setTimeout(() => {
      const need = framesNeedingSize(scene);
      // The tour target is usually off screen until its size is known, so ask for it explicitly.
      sizeQueue.request(tourTarget ? [tourTarget, ...need] : need);
    }, 200);
  });

  // ── Fitting ───────────────────────────────────────────────────────────────
  function targetsOf(entries: app.AtlasIndexEntry[]): FitTarget[] {
    return entries.map((e) => ({
      ra: e.ra,
      dec: e.dec,
      radius: frameExtentDeg(e, sizeQueue.get(e.nasPath)) / 2,
    }));
  }

  /**
   * Fits targets into the canvas area not covered by the object list (left)
   * and, optionally, the frame panel (right), then shifts the centre so they
   * land in the middle of that free area.
   */
  function fitTargets(
    targets: FitTarget[],
    opts: { cluster?: boolean; panel?: boolean; durationMs?: number } = {},
  ) {
    const wide = cam.w >= 760;
    const left = wide && index.length > 0 && !touring ? 250 : 0;
    const right = wide && opts.panel ? 290 : 0;
    const freeW = cam.w - left - right;
    const r = fitView(targets, freeW, cam.h, { cluster: opts.cluster, maxPpd: cam.w / 0.5 });
    if (!r) return;
    const dx = left + freeW / 2 - cam.w / 2; // where the target should sit, relative to centre
    const [ra, dec] = fromTangent(r.ra, r.dec, dx / r.ppd, 0);
    cam.goTo({ ra, dec, ppd: r.ppd }, true, opts.durationMs);
  }

  function fitAll() {
    fitTargets(targetsOf(visibleIndex), {
      panel: panelShown,
    });
  }

  // Fit once the index has loaded and the canvas is actually visible.
  let pendingFit = false;
  function requestFit() {
    pendingFit = true;
    tryPendingFit();
  }
  function tryPendingFit() {
    if (!pendingFit || !active || cam.w < 50 || cam.h < 50 || index.length === 0) return;
    pendingFit = false;
    fitAll();
  }
  $effect(() => {
    void active;
    void cam.w;
    void cam.h;
    untrack(tryPendingFit);
  });

  // ── Showing pictures ──────────────────────────────────────────────────────
  /** Prepares a frame to be shown: retry a failed preview, fetch its size first. */
  function prime(e: app.AtlasIndexEntry) {
    previews.retry(e.nasPath);
    if (!sizeQueue.get(e.nasPath)) sizeQueue.request([e.nasPath, ...framesNeedingSize(scene)]);
  }

  /** Shows a picture on top, with its details; what else is shown stays. */
  function pick(e: app.AtlasIndexEntry) {
    prime(e);
    shown.pick(e.nasPath);
    focus = null;
  }

  function showOnly(e: app.AtlasIndexEntry) {
    prime(e);
    shown.showOnly(e.nasPath);
    focus = null;
  }

  function pickPath(path: string) {
    const e = visibleByPath.get(path);
    if (e) pick(e);
  }

  function togglePath(path: string) {
    const e = visibleByPath.get(path);
    if (!e) return;
    if (shown.has(path)) {
      shown.hide(path);
    } else {
      prime(e);
      shown.show([path]);
    }
  }

  /** Closes the details; the pictures stay. */
  function deselect() {
    shown.selected = null;
    pointed = null;
    focus = null;
  }

  function hideAll() {
    shown.hideAll();
    deselect();
  }

  /**
   * A click on the sky shows every picture there, the smallest on top, and the
   * details of the topmost. `hideTop` (Shift/Ctrl) takes the topmost away when
   * they are all shown already.
   */
  function clickAt(x: number, y: number, hideTop: boolean) {
    const at = framesAt(scene, x, y);
    if (at.length === 0) {
      deselect();
      return;
    }
    const paths = at.map((e) => e.nasPath);
    const fresh = shown.shownByClick(paths);
    if (hideTop && fresh.length === 0) {
      shown.hide(paths[0]);
      return;
    }
    for (const e of at) if (fresh.includes(e.nasPath)) prime(e);
    shown.show([...fresh].reverse());
    shown.selected = fresh[0] ?? paths[0];
    const [ra, dec] = unproject(vp, x, y);
    spot = { ra, dec };
    focus = null;
  }

  /** The next picture at the same spot comes to the front. */
  function nextHere() {
    if (here.length < 2 || !panelEntry) return;
    pick(here[(here.indexOf(panelEntry) + 1) % here.length]);
  }

  function zoomTo(e: app.AtlasIndexEntry) {
    fitTargets(targetsOf([e]), { cluster: false, panel: true });
  }

  /** Shows every picture; again to go back to what was shown before. */
  function showEverything() {
    if (everythingShown) {
      shown.restore();
      return;
    }
    for (const e of visibleIndex) previews.retry(e.nasPath);
    shown.showAll(visibleIndex.map((e) => e.nasPath));
    focus = null;
    fitAll();
  }

  /** What was shown before the tour, which shows one picture at a time. */
  let beforeTour: string[] | null = null;

  function startTour() {
    if (tourFrames.length === 0) return;
    helpOpen = false;
    hovered = [];
    beforeTour = shown.paths;
    const i = tourFrames.findIndex((f) => f.nasPath === panelEntry?.nasPath);
    reel.index = Math.max(0, i);
    reel.playing = true;
    touring = true;
  }

  function stopTour() {
    touring = false;
    if (beforeTour) shown.paths = beforeTour;
    beforeTour = null;
    if (reel.current) {
      spot = null;
      pick(reel.current);
    }
    exitImmersive();
  }

  let tourFramed: string | null = null;

  // Each tour stop: show only it (unless everything already is) …
  $effect(() => {
    const e = reel.current;
    if (!touring || !active || !e) return;
    untrack(() => {
      tourFramed = null;
      hovered = [];
      focus = null;
      previews.retry(e.nasPath);
      if (!everythingShown) {
        shown.paths = [e.nasPath];
        syncPreviews();
      }
      sizeQueue.request([e.nasPath, ...framesNeedingSize(scene)]);
    });
  });

  // … and pan to it once its outline size (and, normally, its preview) is ready, so
  // the camera doesn't settle on a guessed footprint.
  $effect(() => {
    void cacheVersion;
    const e = reel.current;
    if (!touring || !active || !e || tourFramed === e.nasPath) return;
    if (!sizeQueue.get(e.nasPath) && !sizeQueue.isFailed(e.nasPath)) return;
    if (!everythingShown && previews.isLoading(e.nasPath)) return;
    tourFramed = e.nasPath;
    untrack(() => fitTargets(targetsOf([e]), { cluster: false, durationMs: TOUR_PAN_MS }));
  });

  $effect(() => {
    reel.run(touring && active);
  });

  // Leaving the tab ends the tour.
  $effect(() => {
    if (!active && touring) untrack(stopTour);
  });

  /** Shows every picture of an object, its newest on top. */
  function selectGroup(g: ObjectGroup) {
    const top = topFrame(g.frames);
    for (const f of g.frames) prime(f);
    shown.show(g.frames.map((f) => f.nasPath));
    spot = null;
    if (top) pick(top);
    fitTargets(targetsOf(g.frames), { cluster: false, panel: true });
  }

  function openGroupMenu(g: ObjectGroup, x: number, y: number) {
    const object = g.frames.find((f) => f.object)?.object ?? "";
    menu = {
      x,
      y,
      items: [
        { heading: `${g.name} · ${g.count} image${g.count === 1 ? "" : "s"}` },
        { label: "Show", primary: true, run: () => selectGroup(g) },
        {
          label: "Show only this",
          run: () => {
            shown.hideAll();
            selectGroup(g);
          },
        },
        { separator: true },
        ...(onshowobject && object
          ? [{ label: "Show in Library", run: () => onshowobject(object) }]
          : []),
      ],
    };
  }

  function selectCatalog(obj: app.CatalogObject) {
    const ppd = Math.min(Math.max(cam.ppd, cam.w / 30), cam.w / 3);
    cam.goTo({ ra: obj.ra, dec: obj.dec, ppd });
    focus = { ra: obj.ra, dec: obj.dec };
  }

  // ── Cross-view focus ──────────────────────────────────────────────────────
  // A focus request that arrived before the index finished loading.
  let pendingFocusPath: string | null = null;

  /** Centres on one frame and shows it (the viewer library's "Show on Sky Atlas"). */
  export function focusFrame(nasPath: string) {
    const e = atlasEntryFor(index, nasPath);
    if (!e) {
      pendingFocusPath = loading ? nasPath : null;
      return;
    }
    pendingFocusPath = null;
    if (!isFinalImage(e)) return; // raw stacks aren't shown
    pendingFit = false;
    spot = null;
    pick(e);
    zoomTo(e);
  }

  function setFix(path: string, fix: OrientationFix) {
    fixes = { ...fixes, [path]: fix };
  }

  // ── Pointer ───────────────────────────────────────────────────────────────
  function localXY(e: MouseEvent): [number, number] {
    const rect = canvas.getBoundingClientRect();
    return [e.clientX - rect.left, e.clientY - rect.top];
  }

  function onWheel(e: WheelEvent) {
    cam.wheel(e, ...localXY(e));
  }

  function setHovered(at: app.AtlasIndexEntry[]) {
    // The same pictures again: nothing to redraw.
    if (at.length === hovered.length && at.every((e, i) => e === hovered[i])) return;
    hovered = at;
  }

  function onMouseMove(e: MouseEvent) {
    if (cam.dragTo(e)) {
      setHovered([]);
      return;
    }
    if (cam.isPanning) return;
    const [mx, my] = localXY(e);
    setHovered(touring ? [] : framesAt(scene, mx, my));
    hoverX = mx;
    hoverY = my;
  }

  function onMouseUp(e: MouseEvent) {
    if (cam.endDrag() !== "click" || touring) return;
    clickAt(...localXY(e), e.shiftKey || e.ctrlKey || e.metaKey);
  }

  function onDblClick(e: MouseEvent) {
    if (touring || e.shiftKey || e.ctrlKey || e.metaKey) return;
    if (panelEntry && framesAt(scene, ...localXY(e)).includes(panelEntry)) zoomTo(panelEntry);
  }

  // ── Right-click menu ──────────────────────────────────────────────────────
  let menu = $state<{ x: number; y: number; items: ActionMenuItem[] } | null>(null);

  /** The menu of `e`; `at` are all the pictures where it was opened. */
  function frameMenuItems(
    e: app.AtlasIndexEntry,
    at: app.AtlasIndexEntry[] = [],
  ): ActionMenuItem[] {
    const isShown = shown.has(e.nasPath);
    const items: ActionMenuItem[] = [];
    const others = at.filter((o) => o !== e);
    if (others.length > 0) {
      items.push(
        { heading: "Bring to front" },
        ...others.map((o) => ({
          label: gallery ? o.object : o.name,
          hint: o.exposure > 0 ? formatDuration(o.exposure) : undefined,
          run: () => pick(o),
        })),
        { separator: true },
      );
    }
    items.push({ heading: e.object || e.name });
    if (isShown) items.push({ label: "Hide", run: () => togglePath(e.nasPath) });
    else items.push({ label: "Show", primary: true, run: () => pick(e) });
    if (!isShown || shown.paths.length > 1) {
      items.push({ label: "Show only this", run: () => showOnly(e) });
    }
    if (isShown && shown.paths.length > 1) {
      items.push(
        { label: "Bring to front", run: () => pick(e) },
        { label: "Send to back", run: () => shown.toBack(e.nasPath) },
      );
    }
    items.push({ label: "Zoom to image", hint: "Double-click", run: () => zoomTo(e) });
    if (tourFrames.some((f) => f.nasPath === e.nasPath)) {
      items.push({
        label: "Start tour from here",
        run: () => {
          pick(e);
          startTour();
        },
      });
    }
    items.push(
      { separator: true },
      ...fileMenuItems({
        path: e.nasPath,
        desktop: desktopMode && !gallery,
        onopeninlibrary: onframeopen ? () => onframeopen(e.nasPath) : undefined,
      }),
    );
    return items;
  }

  function skyMenuItems(): ActionMenuItem[] {
    const items: ActionMenuItem[] = [
      { label: "Fit all images", hint: "0", run: fitAll },
      {
        label: everythingShown ? "Show what was shown before" : "Show everything",
        disabledReason: visibleIndex.length === 0 ? "No images to show" : undefined,
        run: showEverything,
      },
      {
        label: "Start tour",
        hint: "T",
        disabledReason: tourFrames.length === 0 ? "No images to tour" : undefined,
        run: startTour,
      },
    ];
    if (shown.paths.length > 0) items.push({ label: "Hide all images", run: hideAll });
    items.push(
      { separator: true },
      {
        label: ui.atlasOutlines ? "Hide outlines" : "Show outlines",
        hint: "O",
        run: () => (ui.atlasOutlines = !ui.atlasOutlines),
      },
      ...skyLayers.menuItems(),
      { label: "Help", hint: "?", run: () => (helpOpen = true) },
    );
    return items;
  }

  function onCanvasContextMenu(e: MouseEvent) {
    e.preventDefault();
    if (touring || !hasFinals) return;
    const [mx, my] = localXY(e);
    const at = framesAt(scene, mx, my);
    hovered = [];
    menu = {
      x: e.clientX,
      y: e.clientY,
      items: at.length > 0 ? frameMenuItems(at[0], at) : skyMenuItems(),
    };
  }

  /** The pictures in the side panel offer the same menu as the canvas. */
  function openFrameMenu(nasPath: string, x: number, y: number) {
    const e = index.find((f) => f.nasPath === nasPath);
    if (e) menu = { x, y, items: frameMenuItems(e) };
  }

  // ── Keyboard ──────────────────────────────────────────────────────────────
  let browser = $state<ReturnType<typeof ObjectBrowser> | null>(null);

  function onKeydown(e: KeyboardEvent) {
    if (!active || isTypingTarget(e) || isModalOpen() || menu) return;
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (touring) {
      switch (e.key) {
        case " ":
          reel.toggle();
          break;
        case "ArrowRight":
          reel.next();
          break;
        case "ArrowLeft":
          reel.prev();
          break;
        case "f":
        case "F":
          toggleImmersive(desktopMode);
          break;
        case "q":
        case "Q":
          ui.highQuality = !ui.highQuality;
          break;
        case "Escape":
          if (immersive.on) exitImmersive();
          else stopTour();
          break;
        case "t":
        case "T":
          stopTour();
          break;
        default:
          if (!cam.navKey(e.key)) return;
      }
      e.preventDefault();
      return;
    }
    if (cam.navKey(e.key)) {
      e.preventDefault();
      return;
    }
    switch (e.key) {
      case "0":
        fitAll();
        break;
      case "Escape":
        if (helpOpen) helpOpen = false;
        else if (shown.selected || focus) deselect();
        else return;
        break;
      case "t":
      case "T":
        startTour();
        break;
      case "q":
      case "Q":
        ui.highQuality = !ui.highQuality;
        break;
      case "o":
      case "O":
        ui.atlasOutlines = !ui.atlasOutlines;
        break;
      case "n":
      case "N":
        nextHere();
        break;
      case "?":
        helpOpen = !helpOpen;
        break;
      case "/":
        if (!browser) return;
        browser.focusSearch();
        break;
      default:
        return;
    }
    e.preventDefault();
  }

  // ── Loading ───────────────────────────────────────────────────────────────
  let loadSeq = 0;
  async function loadIndex(fit: boolean) {
    const seq = ++loadSeq;
    if (!rootPath) {
      index = [];
      loading = false;
      return;
    }
    try {
      const result = (await GetAtlasIndex(rootPath)) ?? [];
      if (seq !== loadSeq) return;
      const wasEmpty = index.length === 0;
      index = result;
      loadError = "";
      hovered = [];
      shown.keep(new Set(result.map((e) => e.nasPath)));
      // Fit on first load, and when a scan populates a previously empty atlas.
      if (fit || wasEmpty) requestFit();
      if (pendingFocusPath) focusFrame(pendingFocusPath);
    } catch (err) {
      if (seq === loadSeq) loadError = String(err);
    } finally {
      if (seq === loadSeq) {
        loading = false;
        signalReady();
      }
    }
  }

  let readySignalled = false;
  /** Tells the app the Atlas is up, once its first frame has been painted. */
  function signalReady() {
    if (readySignalled || !onready) return;
    readySignalled = true;
    requestAnimationFrame(() => requestAnimationFrame(() => onready?.()));
  }

  // (Re)load whenever the library root changes — including the first mount.
  $effect(() => {
    void rootPath;
    untrack(() => {
      sizeQueue.reset();
      previews.clear();
      deepZoom.clear();
      hideAll();
      fixes = {};
      loading = true;
      loadError = "";
      loadIndex(true);
    });
  });

  onMount(() => {
    ctx = canvas.getContext("2d");
    dpr = window.devicePixelRatio || 1;

    const ro = new ResizeObserver((entries) => {
      const r = entries[0].contentRect;
      // Hidden tabs report 0×0; keep the last real size.
      if (r.width > 0 && r.height > 0) {
        cam.w = r.width;
        cam.h = r.height;
      }
      dpr = window.devicePixelRatio || 1;
    });
    ro.observe(container);
    if (container.clientWidth > 0 && container.clientHeight > 0) {
      cam.w = container.clientWidth;
      cam.h = container.clientHeight;
    }

    GetCatalog()
      .then((r) => (catalog = r ?? []))
      .catch((err) => toast.error(`Couldn't load the star catalog: ${String(err)}`));

    const unsubUpdated = Events.On("library:updated", () => loadIndex(false));
    // The Atlas shows only public images: marking one in the Library must show here.
    const unsubPublic = Events.On("library:public-changed", () => loadIndex(false));

    return () => {
      ro.disconnect();
      cam.stopAnim();
      if (lazyTimer) clearTimeout(lazyTimer);
      unsubUpdated();
      unsubPublic();
    };
  });

  // ── Help ──────────────────────────────────────────────────────────────────
  const HELP_CONTROLS: [string, string][] = [
    ["Scroll", "Zoom at pointer"],
    ["Drag", "Pan"],
    ["Click", "Show all images there, with details"],
    ["Double-click", "Zoom to the image"],
    ["Shift/Ctrl + click", "Hide the topmost image"],
    ["N", "Next image at the same spot"],
    ["O", "Outlines on / off"],
    ["+  /  −", "Zoom in / out"],
    ["0", "Fit all frames"],
    ["Arrow keys", "Pan"],
    ["/", "Search objects"],
    ["T", "Start / stop the tour (then Space, ← →, F)"],
    ["Esc", "Close the details"],
  ];
  // Colours come from the theme palette's CSS variables on .atlas-root.
  const HELP_LEGEND: ComponentProps<typeof HelpPopover>["legend"] = [
    { color: "var(--atlas-frame)", label: "Your images", shape: "box" },
    { color: "var(--atlas-hovered)", label: "Shown by a click", shape: "box" },
    { color: "var(--atlas-selected)", label: "Pointed at in the panel", shape: "box" },
    { color: "var(--atlas-star)", label: "Catalog stars", shape: "dot" },
    { color: "var(--atlas-dso)", label: "Deep-sky objects", shape: "ring" },
  ];
</script>

<svelte:window onkeydown={onKeydown} />

<div
  class="atlas-root"
  bind:this={container}
  style="{paletteCssVars(palette)}; --controls-row: {barExtra}px"
>
  <canvas
    bind:this={canvas}
    class="atlas-canvas"
    width={Math.round(cam.w * dpr)}
    height={Math.round(cam.h * dpr)}
    style:width="{cam.w}px"
    style:height="{cam.h}px"
    style:cursor={touring && immersive.on && !controlsVisible
      ? "none"
      : cam.isPanning && cam.dragMoved
        ? "grabbing"
        : hovered.length > 0
          ? "pointer"
          : "grab"}
    aria-label="Sky atlas: your frames plotted on the sky"
    onwheel={onWheel}
    onmousemove={onMouseMove}
    onmouseup={onMouseUp}
    ondblclick={onDblClick}
    onmousedown={(e) => cam.beginDrag(e)}
    oncontextmenu={onCanvasContextMenu}
    onmouseleave={() => {
      cam.endDrag();
      hovered = [];
    }}
  ></canvas>

  <AtlasStatus
    {rootPath}
    {loading}
    error={loadError}
    indexed={visibleIndex.length}
    onretry={() => {
      loading = true;
      loadIndex(true);
    }}
    {onscan}
    {gallery}
    {scanning}
    {scanProgress}
    {onnavigate}
  />

  {#if !touring && !loading && !loadError && index.length > 0}
    <ObjectBrowser
      bind:this={browser}
      groups={objectGroups}
      {catalog}
      activeName={activeObject}
      onselectgroup={selectGroup}
      onmenugroup={openGroupMenu}
      onselectcatalog={selectCatalog}
    />
  {/if}

  {#if !touring && hasFinals}
    <SkyBar {cam} bind:extraHeight={barExtra}>
      {#snippet info()}
        <span>
          {visibleIndex.length} image{visibleIndex.length === 1 ? "" : "s"}{shownEntries.length > 0
            ? ` · ${shownEntries.length} shown`
            : ""}
        </span>
      {/snippet}
      {#snippet actions()}
        <!-- First in the bar, so the others stay put when it comes and goes. -->
        {#if shownEntries.length > 0}
          <SkyButton title="Hide all images" onclick={hideAll}>Hide all</SkyButton>
        {/if}
        <SkyButton
          active={everythingShown}
          disabled={visibleIndex.length === 0}
          title={everythingShown ? "Back to what was shown before" : "Show all images"}
          onclick={showEverything}>Show everything</SkyButton
        >
        <SkyButton
          disabled={tourFrames.length === 0}
          title="Pan from image to image (T)"
          onclick={startTour}>▶ Tour</SkyButton
        >
        <SkyButton
          active={ui.highQuality}
          title="High quality: show the processed FITS (full dynamic range, heavier) instead of the image export (Q)"
          onclick={() => (ui.highQuality = !ui.highQuality)}>HQ</SkyButton
        >
        <SkyButton
          active={ui.atlasOutlines}
          title="Outline the images that aren't shown (O)"
          onclick={() => (ui.atlasOutlines = !ui.atlasOutlines)}>Outlines</SkyButton
        >
      {/snippet}
      {#snippet help()}
        <HelpPopover
          bind:open={helpOpen}
          view="Sky Atlas"
          controls={HELP_CONTROLS}
          legend={HELP_LEGEND}
          note="North is up, East is left. Only plate-solved images are shown."
        />
      {/snippet}
    </SkyBar>
    <SkyZoom {cam} onfit={fitAll} fitLabel="Fit all frames" />
  {/if}

  {#if sizesBusy > 0 || previewsBusy > 0}
    <div class="atlas-busy" role="status">
      <div class="busy-spinner" aria-hidden="true"></div>
      <span
        >{previewsBusy > 1
          ? `Loading previews… (${previewsBusy})`
          : previewsBusy > 0
            ? "Loading preview…"
            : `Loading frame outlines… (${sizesBusy})`}</span
      >
    </div>
  {/if}

  {#if hovered.length > 0 && ui.atlasOutlines && !touring && !cam.isPanning && !helpOpen && !menu}
    <AtlasTooltip entries={hovered} x={hoverX} y={hoverY} boundsW={cam.w} boundsH={cam.h} />
  {/if}

  {#if panelEntry && panelShown}
    <AtlasPanel
      entry={panelEntry}
      size={cacheVersion >= 0 ? sizeQueue.get(panelEntry.nasPath) : undefined}
      {here}
      shown={shownEntries}
      previewLoading={cacheVersion >= 0 && previews.isLoading(panelEntry.nasPath)}
      fix={fixes[panelEntry.nasPath] ?? NO_FIX}
      onclose={deselect}
      onpick={pickPath}
      ontoggle={togglePath}
      onhideall={hideAll}
      onpoint={(path) => (pointed = path)}
      onfixchange={(fix) => panelEntry && setFix(panelEntry.nasPath, fix)}
      onopen={onframeopen}
      {onshowin3d}
      onmenu={openFrameMenu}
      {gallery}
    />
  {/if}

  {#if menu}
    <ActionMenu x={menu.x} y={menu.y} items={menu.items} onclose={() => (menu = null)} />
  {/if}

  {#if touring}
    {#if reel.current}
      {@const facts = [
        telescopeLabel(reel.current.name, reel.current.telescope),
        reel.current.exposure > 0 && formatDuration(reel.current.exposure),
      ].filter(Boolean)}
      <div class="tour-caption">
        {objectKey(reel.current)}
        <span class="tour-facts">{facts.join(" · ")}</span>
      </div>
    {/if}
    <ReelControls
      {reel}
      fullscreen={immersive.on}
      onfullscreen={() => toggleImmersive(desktopMode)}
      onstop={stopTour}
      hq={{ value: ui.highQuality, onchange: (v) => (ui.highQuality = v) }}
      autohide={immersive.on}
      bind:visible={controlsVisible}
    />
  {/if}
</div>

<style>
  .atlas-root {
    flex: 1;
    position: relative;
    overflow: hidden;
    background: var(--atlas-bg);
    display: flex;
    align-items: stretch;
  }

  .atlas-canvas {
    display: block;
    position: absolute;
    inset: 0;
    z-index: 0;
  }

  /* Name of the object the tour is at */
  .tour-caption {
    position: absolute;
    top: 16px;
    left: 20px;
    font-size: var(--fs-xl);
    font-weight: 500;
    color: var(--text-primary);
    text-shadow: 0 1px 6px rgb(0 0 0 / 0.7);
    pointer-events: none;
    z-index: 20;
  }

  .tour-facts {
    margin-left: 6px;
    font-size: var(--fs-lg);
    font-weight: 400;
    color: var(--text-secondary);
  }

  /* Background-loading indicator, bottom-centre */

  .atlas-busy {
    position: absolute;
    bottom: 16px;
    left: 50%;
    transform: translateX(-50%);
    display: flex;
    align-items: center;
    gap: 8px;
    background: color-mix(in srgb, var(--bg-panel) 94%, transparent);
    border: 1px solid var(--border-accent);
    border-radius: 5px;
    padding: 5px 12px;
    font-size: var(--fs-xs);
    color: var(--text-primary);
    z-index: 25;
    pointer-events: none;
  }
  .busy-spinner {
    width: 14px;
    height: 14px;
    border: 2px solid color-mix(in srgb, var(--accent) 25%, transparent);
    border-top-color: var(--accent);
    border-radius: 50%;
    animation: spin 0.9s linear infinite;
    flex-shrink: 0;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
