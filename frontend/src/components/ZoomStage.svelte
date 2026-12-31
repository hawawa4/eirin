<script lang="ts">
  // A finished picture fitted to the area: scroll, pinch or double-click to
  // zoom, drag to pan. Sharper previews are fetched as it grows on screen, and
  // past the largest one a very large picture's tiles (lib/tiles).
  import { onDestroy, untrack, type Snippet } from "svelte";
  import { fade } from "svelte/transition";
  import { LEVELS, NATIVE, levelFor, levelRank, loadImage, previewUrl } from "../lib/images";
  import { TileSet } from "../lib/tiles/tileSet";

  interface Props {
    /** The file on show. */
    path: string;
    alt: string;
    /** Names the picture: a new one starts fitted (another file of the same one doesn't). */
    picture: string;
    /** The file whose small preview stands in until the sharp one is in. */
    thumb?: string;
    /** Preview level fetched first. */
    firstLevel?: number;
    /** Room kept free around the fitted picture. */
    insets?: { top: number; right: number; bottom: number; left: number };
    /** 1 = fitted. */
    zoom?: number;
    /** A click beside the fitted picture. */
    onbeside?: () => void;
    /** A sideways swipe over the fitted picture: 1 = to the next one. */
    onswipe?: (step: 1 | -1) => void;
    children?: Snippet;
  }

  let {
    path,
    alt,
    picture,
    thumb = path,
    firstLevel = LEVELS[0],
    insets = { top: 16, right: 16, bottom: 16, left: 16 },
    zoom = $bindable(1),
    onbeside,
    onswipe,
    children,
  }: Props = $props();

  const MAX_ZOOM = 16;
  /** Screen pixels per picture pixel a very large picture can be zoomed to. */
  const MAX_TILED_SCALE = 2;
  /** Room left beside a picture dragged to its edge. */
  const EDGE = 64;
  const SWIPE_PX = 60;
  const LARGEST = LEVELS[LEVELS.length - 1];
  const FADE_MS = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ? 0 : 200;

  let stageW = $state(0);
  let stageH = $state(0);
  /** Picture aspect (w/h), known once one of its previews has loaded. */
  let aspect = $state(1);
  let tx = $state(0);
  let ty = $state(0);

  /** The picture's box at zoom 1: as large as fits. */
  let fit = $derived.by(() => {
    const w = Math.max(stageW - insets.left - insets.right, 1);
    const h = Math.max(stageH - insets.top - insets.bottom, 1);
    return w / h > aspect ? { w: h * aspect, h } : { w, h: w / aspect };
  });
  /** Middle of the picture when it hasn't been dragged. */
  let midX = $derived((stageW + insets.left - insets.right) / 2);
  let midY = $derived((stageH + insets.top - insets.bottom) / 2);

  /**
   * Where the picture is now. It is laid out at this size rather than scaled up
   * from the fitted one: browsers round a box to whole pixels before scaling
   * it, which would put the preview beside its own tiles.
   */
  let box = $derived.by(() => {
    const w = fit.w * zoom;
    const h = fit.h * zoom;
    return { x: midX + tx - w / 2, y: midY + ty - h / 2, w, h };
  });

  // ── Tiles ─────────────────────────────────────────────────────────────────
  let wanted = $derived(levelFor(Math.max(fit.w, fit.h) * zoom));
  let tiles = $state.raw<TileSet | null>(null);
  /** Counts the changes inside `tiles`. */
  let tilesVersion = $state(0);

  $effect(() => {
    const file = path;
    if (tiles && tiles.path !== file) {
      tiles.dispose();
      tiles = null;
    }
    if (wanted === NATIVE && !tiles) {
      tiles = new TileSet(file, 0, () => tilesVersion++);
      tiles.open();
    }
  });
  onDestroy(() => tiles?.dispose());

  let size = $derived(tilesVersion >= 0 ? (tiles?.size ?? null) : null);
  let maxZoom = $derived(
    size
      ? Math.max(
          MAX_ZOOM,
          (MAX_TILED_SCALE * size.width) / (fit.w * (window.devicePixelRatio || 1)),
        )
      : MAX_ZOOM,
  );
  // The small previews' sides are rounded; the full size places tiles exactly.
  $effect(() => {
    if (size) aspect = size.width / size.height;
  });

  // ── Preview ───────────────────────────────────────────────────────────────
  /** Its native preview only for a picture without tiles. */
  let level = $derived.by(() => {
    const want = levelRank(wanted) < levelRank(firstLevel) ? firstLevel : wanted;
    if (want !== NATIVE) return want;
    return tilesVersion >= 0 && tiles?.untiled ? NATIVE : LARGEST;
  });
  /** The preview on screen; replaced once a sharper one has been decoded. */
  let shown = $state.raw<{ path: string; level: number; src: string } | null>(null);
  /** It has faded in, so the blurred stand-in can go. */
  let covered = $state(false);
  let failed = $state(false);

  $effect(() => {
    void picture;
    shown = null;
    covered = false;
    reset();
  });

  let loadSeq = 0;
  $effect(() => {
    void picture;
    const file = path;
    const want = level;
    const cur = untrack(() => shown);
    if (cur?.path === file && levelRank(cur.level) >= levelRank(want)) return;
    const seq = ++loadSeq;
    failed = false;
    const src = previewUrl(file, want, 0);
    loadImage(src)
      .then((img) => {
        if (seq !== loadSeq) return;
        setAspect(img);
        shown = { path: file, level: want, src };
      })
      .catch(() => {
        if (seq === loadSeq && shown?.path !== file) failed = true;
      });
  });

  function setAspect(img: HTMLImageElement) {
    if (!size && img.naturalWidth > 0 && img.naturalHeight > 0) {
      aspect = img.naturalWidth / img.naturalHeight;
    }
  }

  // ── Drawing the tiles ─────────────────────────────────────────────────────
  let canvas = $state<HTMLCanvasElement>();
  let deep = $derived(size !== null && wanted === NATIVE);
  let wantTimer: ReturnType<typeof setTimeout> | null = null;
  let wantedZoom = 0;

  /** Asks for the tiles in view. */
  function wantTiles() {
    const { x, y, w, h } = box;
    wantedZoom = zoom;
    tiles?.want(
      { x: -x / w, y: -y / h, w: stageW / w, h: stageH / h },
      (width) => (w * (window.devicePixelRatio || 1)) / width,
    );
  }

  $effect(() => {
    void [tilesVersion, box, stageW, stageH];
    if (wantTimer) clearTimeout(wantTimer);
    if (!deep || !canvas) {
      tiles?.rest();
      return;
    }
    // At once while panning, but only once a zoom settles: the levels passed
    // on the way aren't worth fetching.
    if (zoom === wantedZoom) wantTiles();
    else wantTimer = setTimeout(() => (wantTiles(), drawTiles()), 100);
    drawTiles();
    return () => wantTimer && clearTimeout(wantTimer);
  });

  function drawTiles() {
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;
    const dpr = window.devicePixelRatio || 1;
    const cw = Math.round(stageW * dpr);
    const ch = Math.round(stageH * dpr);
    if (canvas.width !== cw) canvas.width = cw;
    if (canvas.height !== ch) canvas.height = ch;
    ctx.clearRect(0, 0, cw, ch);
    ctx.imageSmoothingQuality = "high";
    const w = box.w * dpr;
    const h = box.h * dpr;
    const left = box.x * dpr;
    const top = box.y * dpr;
    tiles?.draw((bmp, part) => {
      // Whole device pixels, so neighbours meet without a seam.
      const x0 = Math.round(left + part.x * w);
      const y0 = Math.round(top + part.y * h);
      const x1 = Math.round(left + (part.x + part.w) * w);
      const y1 = Math.round(top + (part.y + part.h) * h);
      ctx.drawImage(bmp, x0, y0, x1 - x0, y1 - y0);
    });
  }

  // ── Zoom and pan ──────────────────────────────────────────────────────────
  export function reset() {
    zoom = 1;
    tx = 0;
    ty = 0;
  }

  /** Zooms by `f` about the middle of the area. */
  export function zoomBy(f: number) {
    zoomAt(f, stageW / 2, stageH / 2);
  }

  /** Keeps the picture from being dragged out of the view. */
  function clampPan() {
    const mx = Math.max(0, (fit.w * zoom - stageW) / 2 + EDGE);
    const my = Math.max(0, (fit.h * zoom - stageH) / 2 + EDGE);
    tx = Math.min(mx, Math.max(-mx, tx));
    ty = Math.min(my, Math.max(-my, ty));
  }

  /** Zooms by `f` keeping the point under (x, y) (stage pixels) in place. */
  function zoomAt(f: number, x: number, y: number) {
    const z = Math.min(maxZoom, Math.max(1, zoom * f));
    const cx = x - midX;
    const cy = y - midY;
    tx = cx - ((cx - tx) * z) / zoom;
    ty = cy - ((cy - ty) * z) / zoom;
    zoom = z;
    if (z === 1) reset();
    else clampPan();
  }

  let stage: HTMLElement;
  function local(e: { clientX: number; clientY: number }) {
    const r = stage.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  function onwheel(e: WheelEvent) {
    e.preventDefault();
    const px = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaMode === 2 ? e.deltaY * 400 : e.deltaY;
    const p = local(e);
    zoomAt(Math.exp(-px * 0.0025), p.x, p.y);
  }

  /** Fingers (or the mouse button) down, by pointer. */
  // eslint-disable-next-line svelte/prefer-svelte-reactivity -- only read by the handlers
  const pointers = new Map<number, { x: number; y: number }>();
  /** The gesture under way: where it started, on what, and whether it moved. */
  let gesture: { x: number; y: number; onPicture: boolean; moved: boolean } | null = null;

  function onpointerdown(e: PointerEvent) {
    const target = e.target as Element;
    if (e.button !== 0 || target.closest("button, a")) return;
    const p = local(e);
    pointers.set(e.pointerId, p);
    stage.setPointerCapture(e.pointerId);
    if (pointers.size === 1) {
      gesture = { ...p, onPicture: !!target.closest(".zs-picture"), moved: false };
    } else if (gesture) {
      gesture.moved = true; // a pinch, never a click
    }
  }
  function onpointermove(e: PointerEvent) {
    const from = pointers.get(e.pointerId);
    if (!from || !gesture) return;
    const to = local(e);
    if (pointers.size === 1) {
      if (!gesture.moved && Math.hypot(to.x - gesture.x, to.y - gesture.y) < 4) return;
      gesture.moved = true;
      pointers.set(e.pointerId, to);
      if (zoom === 1) return;
      tx += to.x - from.x;
      ty += to.y - from.y;
      clampPan();
      return;
    }
    const other = [...pointers].find(([id]) => id !== e.pointerId)![1];
    pointers.set(e.pointerId, to);
    const before = Math.hypot(from.x - other.x, from.y - other.y);
    const after = Math.hypot(to.x - other.x, to.y - other.y);
    if (before < 1) return;
    // The point between the fingers stays between them.
    tx += (to.x - from.x) / 2;
    ty += (to.y - from.y) / 2;
    zoomAt(after / before, (to.x + other.x) / 2, (to.y + other.y) / 2);
  }
  let pinched = false;
  function onpointerup(e: PointerEvent) {
    if (!pointers.has(e.pointerId)) return;
    if (pointers.size > 1) pinched = true;
    pointers.delete(e.pointerId);
    if (pointers.size > 0) return;
    const g = gesture;
    const wasPinch = pinched;
    gesture = null;
    pinched = false;
    if (!g || wasPinch || zoom !== 1 || e.type === "pointercancel") return;
    const dx = local(e).x - g.x;
    if (!g.moved) {
      if (!g.onPicture) onbeside?.();
    } else if (e.pointerType === "touch" && Math.abs(dx) > SWIPE_PX) {
      onswipe?.(dx > 0 ? -1 : 1);
    }
  }
  function ondblclick(e: MouseEvent) {
    if ((e.target as Element).closest("button, a")) return;
    if (zoom > 1) reset();
    else {
      const p = local(e);
      zoomAt(3, p.x, p.y);
    }
  }
</script>

<div
  class="zs"
  class:zoomed={zoom > 1}
  bind:this={stage}
  bind:clientWidth={stageW}
  bind:clientHeight={stageH}
  {onwheel}
  {onpointerdown}
  {onpointermove}
  {onpointerup}
  onpointercancel={onpointerup}
  {ondblclick}
  role="presentation"
>
  <div
    class="zs-picture"
    style:width="{box.w}px"
    style:height="{box.h}px"
    style:transform="translate({box.x}px, {box.y}px)"
  >
    {#if !covered}
      <img
        class="thumb"
        src={previewUrl(thumb, LEVELS[0], 0)}
        alt=""
        aria-hidden="true"
        draggable="false"
        onload={(e) => !shown && setAspect(e.currentTarget as HTMLImageElement)}
      />
    {/if}
    {#if shown}
      <img
        src={shown.src}
        {alt}
        draggable="false"
        in:fade={{ duration: FADE_MS }}
        onintroend={() => (covered = true)}
      />
    {/if}
  </div>
  {#if deep}
    <canvas bind:this={canvas} aria-hidden="true"></canvas>
  {/if}
  {#if failed}
    <p class="failed" role="alert">This picture couldn't be loaded.</p>
  {/if}
  {@render children?.()}
</div>

<style>
  .zs {
    position: relative;
    width: 100%;
    height: 100%;
    overflow: hidden;
    touch-action: none;
    cursor: zoom-in;
  }
  .zs.zoomed {
    cursor: grab;
  }
  .zs.zoomed:active {
    cursor: grabbing;
  }
  .zs-picture {
    position: absolute;
    left: 0;
    top: 0;
    box-shadow: 0 8px 40px rgb(0 0 0 / 0.6);
  }
  .zs-picture img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    display: block;
    user-select: none;
    -webkit-user-drag: none;
  }
  .thumb {
    filter: blur(4px);
  }
  canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }
  .failed {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
    font-size: var(--fs-md);
    color: #c8c8d0;
  }
</style>
