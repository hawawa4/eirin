// ── Atlas renderer ──────────────────────────────────────────────────────────

import type * as app from "$models/app";
import { imageMap, piecesNeeded, polygonBounds, polygonOnScreen, type ImageMap } from "./footprint";
import type { Viewport } from "./projection";
import type { Rect } from "../tiles/pyramid";
import { drawSky } from "./drawSky";
import { LABEL_FONT, LABEL_FONT_EMPHASIS, LABEL_FONT_SMALL, type LabelPlacer } from "./labels";
import { rgba, type AtlasPalette } from "./palette";
import { frameShape, type AtlasScene, type FrameShape } from "./scene";

/** Frames whose footprint is smaller than this get an extra centre marker so they stay findable. */
const SMALL_FOOTPRINT_PX = 16;

export function drawScene(ctx: CanvasRenderingContext2D, scene: AtlasScene): void {
  drawSky(ctx, scene, (labels) => drawFrames(ctx, scene, labels));
}

function drawFrames(ctx: CanvasRenderingContext2D, scene: AtlasScene, labels: LabelPlacer) {
  const shown = new Set(scene.shown.map((e) => e.nasPath));

  ctx.save();
  // Bottom layer: the outlines of the frames that aren't shown
  if (scene.outlines) {
    for (const entry of scene.frames) {
      if (shown.has(entry.nasPath) || scene.hovered.has(entry.nasPath)) continue;
      drawFrame(ctx, scene, labels, entry, "normal");
    }
  }
  // Shown pictures in z-order (first = bottom, last = top)
  for (const entry of scene.shown) drawFrame(ctx, scene, labels, entry, "selected");
  // Hovered outlines on top, so they are never hidden
  for (const entry of scene.frames) {
    if (scene.hovered.has(entry.nasPath) && !shown.has(entry.nasPath)) {
      drawFrame(ctx, scene, labels, entry, "hovered");
    }
  }
  const pointed = scene.pointed && scene.frames.find((e) => e.nasPath === scene.pointed);
  if (pointed) drawPointed(ctx, scene, pointed);
  ctx.restore();
}

/** Outlines the frame pointed at in the panel, whether or not it is shown. */
function drawPointed(ctx: CanvasRenderingContext2D, scene: AtlasScene, entry: app.AtlasIndexEntry) {
  const shape = frameShape(scene, entry);
  if (!shape) return;
  if (shape.kind === "dot") {
    drawMarker(ctx, scene.palette, shape, "selected");
    return;
  }
  tracePoly(ctx, shape.pts);
  ctx.strokeStyle = strokeFor(scene.palette, "selected");
  ctx.lineWidth = 2;
  ctx.stroke();
}

type FrameState = "normal" | "selected" | "hovered";

function stateColor(pal: AtlasPalette, state: FrameState) {
  return state === "hovered" ? pal.hovered : state === "selected" ? pal.selected : pal.frame;
}

function strokeFor(pal: AtlasPalette, state: FrameState): string {
  const a = state === "hovered" ? 0.95 : state === "selected" ? 0.85 : 0.6;
  return rgba(stateColor(pal, state), a);
}

function fillFor(pal: AtlasPalette, state: FrameState): string {
  const a = state === "hovered" ? 0.22 : state === "selected" ? 0.12 : 0.1;
  return rgba(stateColor(pal, state), a);
}

function labelFor(pal: AtlasPalette, state: FrameState): string {
  return state === "hovered"
    ? rgba(pal.hoveredLabel)
    : state === "selected"
      ? rgba(pal.selectedLabel)
      : rgba(pal.frameLabel, 0.95);
}

function tracePoly(ctx: CanvasRenderingContext2D, pts: [number, number][]) {
  ctx.beginPath();
  ctx.moveTo(pts[0][0], pts[0][1]);
  for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i][0], pts[i][1]);
  ctx.closePath();
}

function drawFrame(
  ctx: CanvasRenderingContext2D,
  scene: AtlasScene,
  labels: LabelPlacer,
  entry: app.AtlasIndexEntry,
  state: FrameState,
) {
  const shape = frameShape(scene, entry);
  if (!shape) return;
  const { vp, palette: pal } = scene;
  const name = entry.object || entry.name;
  const emphasis = state !== "normal";

  if (shape.kind === "dot") {
    labels.avoid(shape.cx - 6, shape.cy - 6, 12, 12);
    drawMarker(ctx, pal, shape, state);
    if (scene.showLabels && (emphasis || vp.ppd >= 3)) {
      labels.place(ctx, name, shape.cx + 9, shape.cy + 4, {
        font: emphasis ? LABEL_FONT_EMPHASIS : LABEL_FONT_SMALL,
        color: labelFor(pal, emphasis ? "selected" : "normal"),
        force: emphasis,
        bg: emphasis,
      });
    }
    return;
  }

  const { pts } = shape;
  if (!polygonOnScreen(pts, vp, 0)) return;
  const [x0, y0, x1, y1] = polygonBounds(pts);
  labels.avoid(x0, y0, x1 - x0, y1 - y0);

  const img = state === "selected" ? scene.preview(entry.nasPath) : undefined;
  if (img) {
    // No frame around it: pictures next to each other make one mosaic.
    drawPicture(ctx, scene, entry, img, pts);
    return;
  }

  const loading = state === "selected" && scene.previewLoading(entry.nasPath);
  tracePoly(ctx, pts);
  ctx.fillStyle = fillFor(pal, state);
  ctx.fill();
  ctx.strokeStyle = strokeFor(pal, state);
  ctx.lineWidth = state === "hovered" ? 2 : state === "selected" ? 1.8 : 1.2;
  if (loading) ctx.setLineDash([6, 4]);
  ctx.stroke();
  ctx.setLineDash([]);

  if (shape.span < SMALL_FOOTPRINT_PX) drawMarker(ctx, pal, shape, state, 2.5);

  // Corner ticks give footprints a "finder chart" feel instead of a flat box
  if (emphasis && shape.span >= 40) {
    const tick = Math.min(14, shape.span / 6);
    ctx.strokeStyle = strokeFor(pal, state);
    ctx.lineWidth = 2;
    for (const [vx, vy] of pts) {
      const dx = vx < shape.cx ? 1 : -1;
      const dy = vy < shape.cy ? 1 : -1;
      ctx.beginPath();
      ctx.moveTo(vx, vy + dy * tick);
      ctx.lineTo(vx, vy);
      ctx.lineTo(vx + dx * tick, vy);
      ctx.stroke();
    }
  }

  if (scene.showLabels) {
    const text = loading ? `${name} — loading…` : name;
    const big = shape.span >= 60;
    labels.place(ctx, text, big ? shape.cx : shape.cx + shape.span / 2 + 6, shape.cy + 5, {
      font: emphasis ? LABEL_FONT_EMPHASIS : LABEL_FONT,
      color: labelFor(pal, state),
      align: big ? "center" : "left",
      force: emphasis,
      bg: emphasis,
    });
  }
}

function drawMarker(
  ctx: CanvasRenderingContext2D,
  pal: AtlasPalette,
  shape: FrameShape,
  state: FrameState,
  radius?: number,
) {
  const r = radius ?? (state === "selected" ? 5.5 : state === "hovered" ? 5 : 4);
  const { cx, cy } = shape;
  if (state !== "normal") {
    const glow = ctx.createRadialGradient(cx, cy, 0, cx, cy, r * 3.2);
    const c = stateColor(pal, state);
    glow.addColorStop(0, rgba(c, 0.4));
    glow.addColorStop(1, rgba(c, 0));
    ctx.fillStyle = glow;
    ctx.beginPath();
    ctx.arc(cx, cy, r * 3.2, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.beginPath();
  ctx.arc(cx, cy, r, 0, Math.PI * 2);
  ctx.fillStyle = rgba(stateColor(pal, state), state === "normal" ? 0.8 : 0.95);
  ctx.fill();
  ctx.strokeStyle = rgba(pal.ink, 0.8);
  ctx.lineWidth = 1;
  ctx.stroke();
}

const WHOLE: Rect = { x: 0, y: 0, w: 1, h: 1 };

/**
 * Draws a frame's preview in its footprint, and over it the tiles of a very
 * large picture that is zoomed in (each in its own true place).
 */
function drawPicture(
  ctx: CanvasRenderingContext2D,
  scene: AtlasScene,
  entry: app.AtlasIndexEntry,
  img: ImageBitmap,
  pts: [number, number][],
) {
  const { vp } = scene;
  const size = scene.size(entry.nasPath);
  if (!size) return;
  const at = imageMap(vp, entry, size, scene.rotation(entry));
  const n = piecesNeeded(pts);
  ctx.save();
  // Shrinking a sharper level than needed (just zoomed out) aliases with the
  // default filter; "high" averages like a mipmap.
  ctx.imageSmoothingQuality = "high";
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      drawPiece(ctx, vp, at, img, WHOLE, { x: x / n, y: y / n, w: 1 / n, h: 1 / n });
    }
  }
  scene.tiles(entry.nasPath)?.draw((bmp, part) => drawPiece(ctx, vp, at, bmp, part, part));
  ctx.restore();
}

/**
 * Draws `piece` of a picture from `img`, which holds its part `held` (both in
 * fractions of the picture). Three projected corners give an affine frame, so
 * the piece lands where it belongs, including the local tilt of North away
 * from the view centre.
 */
function drawPiece(
  ctx: CanvasRenderingContext2D,
  vp: Viewport,
  at: ImageMap,
  img: ImageBitmap,
  held: Rect,
  piece: Rect,
) {
  const tl = at(piece.x, piece.y);
  const tr = at(piece.x + piece.w, piece.y);
  const br = at(piece.x + piece.w, piece.y + piece.h);
  const bl = at(piece.x, piece.y + piece.h);
  if (!tl || !tr || !br || !bl || !polygonOnScreen([tl, tr, br, bl], vp, 2)) return;
  // The piece in image pixels.
  const kx = img.width / held.w;
  const ky = img.height / held.h;
  const sx = (piece.x - held.x) * kx;
  const sy = (piece.y - held.y) * ky;
  const sw = piece.w * kx;
  const sh = piece.h * ky;
  ctx.save();
  ctx.transform(
    (tr[0] - tl[0]) / sw,
    (tr[1] - tl[1]) / sw,
    (bl[0] - tl[0]) / sh,
    (bl[1] - tl[1]) / sh,
    tl[0],
    tl[1],
  );
  const width = Math.max(1, Math.hypot(tr[0] - tl[0], tr[1] - tl[1]));
  if (piece === held) {
    // A tile: half a pixel larger all round, or its soft edges would let a
    // line of the preview below through where two of them meet.
    const over = (0.5 * sw) / width;
    ctx.drawImage(img, -over, -over, sw + 2 * over, sh + 2 * over);
  } else if (sw >= img.width) {
    ctx.drawImage(img, 0, 0);
  } else {
    // Each piece runs a little under the next, so no line of sky shows between.
    const over = 1 + (1.5 * sw) / width;
    const w = Math.min(sw + over, img.width - sx);
    const h = Math.min(sh + over, img.height - sy);
    ctx.drawImage(img, sx, sy, w, h, 0, 0, w, h);
  }
  ctx.restore();
}
