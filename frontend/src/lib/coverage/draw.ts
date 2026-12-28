// ── Coverage renderer ───────────────────────────────────────────────────────
// The atlas's sky, with each cluster drawn as its scope-coloured
// outline: dashed when the position is estimated, gold when selected.
// Processed images are dotted white outlines on top, for reference.

import type * as app from "$models/app";
import { drawSky } from "../atlas/drawSky";
import { polygonBounds, polygonOnScreen } from "../atlas/footprint";
import {
  LABEL_FONT,
  LABEL_FONT_EMPHASIS,
  LABEL_FONT_SMALL,
  type LabelPlacer,
} from "../atlas/labels";
import { project } from "../atlas/projection";
import { rgba, type AtlasPalette, type RGB } from "../atlas/palette";
import { clusterShape, type ClusterShape, type CoverageScene } from "./scene";
import { clusterName } from "./selection";

type ClusterState = "normal" | "selected" | "hovered";

/** Outlines at least this big (px) get their label centred inside. */
const INNER_LABEL_PX = 70;

export function drawCoverage(ctx: CanvasRenderingContext2D, scene: CoverageScene): void {
  drawSky(ctx, scene, (labels) => drawFramings(ctx, scene, labels));
}

function drawFramings(ctx: CanvasRenderingContext2D, scene: CoverageScene, labels: LabelPlacer) {
  const placed = placeClusters(scene);
  const processed = placeProcessed(scene);
  ctx.save();
  for (const p of placed) {
    if (p.shape.kind === "poly") avoidPoly(labels, p.shape.pts);
    else labels.avoid(p.shape.cx - 6, p.shape.cy - 6, 12, 12);
    drawShape(ctx, scene, p);
  }
  for (const pts of processed) {
    if (!pts) continue;
    avoidPoly(labels, pts);
    drawProcessed(ctx, scene, pts);
  }
  // Labels in priority order: selection/hover, framings, then processed.
  if (scene.showLabels) {
    for (let i = placed.length - 1; i >= 0; i--) drawLabel(ctx, scene, labels, placed[i]);
    processed.forEach((pts, i) => {
      if (pts) drawProcessedLabel(ctx, scene, labels, pts, scene.processed[i]);
    });
  }
  ctx.restore();
}

function avoidPoly(labels: LabelPlacer, pts: [number, number][]) {
  const [x0, y0, x1, y1] = polygonBounds(pts);
  labels.avoid(x0, y0, x1 - x0, y1 - y0);
}

interface Placed {
  c: app.CoverageCluster;
  shape: ClusterShape;
  state: ClusterState;
  selected: boolean;
}

/** Clusters on screen, bottom to top: big outlines first so smaller ones stay visible, then the selection, then the hovered one. */
function placeClusters(scene: CoverageScene): Placed[] {
  const placed: Placed[] = [];
  for (const c of scene.clusters) {
    const shape = clusterShape(scene.vp, c);
    if (!shape) continue;
    if (shape.kind === "poly" && !polygonOnScreen(shape.pts, scene.vp, 0)) continue;
    const selected = scene.selected.has(c.id);
    const state: ClusterState =
      c.id === scene.hoveredId ? "hovered" : selected ? "selected" : "normal";
    placed.push({ c, shape, state, selected });
  }
  const rank = (p: Placed) => (p.state === "hovered" ? 2 : p.state === "selected" ? 1 : 0);
  const area = (p: Placed) => (p.shape.kind === "poly" ? p.shape.area : 0);
  return placed.sort((a, b) => rank(a) - rank(b) || area(b) - area(a));
}

/** Screen corners of each processed footprint (index-aligned with scene.processed; null when off-plane). */
function placeProcessed(scene: CoverageScene): ([number, number][] | null)[] {
  return scene.processed.map((f) => {
    const pts: [number, number][] = [];
    for (const p of f.hull) {
      const q = project(scene.vp, p.ra, p.dec);
      if (!q) return null;
      pts.push(q);
    }
    return pts.length >= 3 && polygonOnScreen(pts, scene.vp, 0) ? pts : null;
  });
}

function drawProcessed(
  ctx: CanvasRenderingContext2D,
  scene: CoverageScene,
  pts: [number, number][],
) {
  const pal = scene.palette;
  ctx.beginPath();
  ctx.moveTo(pts[0][0], pts[0][1]);
  for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i][0], pts[i][1]);
  ctx.closePath();
  ctx.fillStyle = rgba(pal.star, 0.05);
  ctx.fill();
  ctx.strokeStyle = rgba(pal.star, 0.85);
  ctx.lineWidth = 1.5;
  ctx.setLineDash([2, 3]);
  ctx.stroke();
  ctx.setLineDash([]);
}

/** "✓ M 42" just above the footprint's top corner. */
function drawProcessedLabel(
  ctx: CanvasRenderingContext2D,
  scene: CoverageScene,
  labels: LabelPlacer,
  pts: [number, number][],
  f: app.ProcessedFootprint,
) {
  let top = pts[0];
  for (const p of pts) if (p[1] < top[1]) top = p;
  labels.place(ctx, `✓ ${f.object || f.name}`, top[0], top[1] - 6, {
    font: LABEL_FONT_SMALL,
    color: rgba(scene.palette.starLabel, 0.95),
    align: "center",
  });
}

function colourOf(scene: CoverageScene, p: Placed): RGB {
  return p.selected ? scene.palette.selected : scene.scopeColor(p.c.scope);
}

function drawShape(ctx: CanvasRenderingContext2D, scene: CoverageScene, p: Placed) {
  const col = colourOf(scene, p);
  const { shape, state } = p;

  if (shape.kind === "dot") {
    drawMarker(ctx, scene.palette, shape.cx, shape.cy, col, state);
    return;
  }

  ctx.beginPath();
  ctx.moveTo(shape.pts[0][0], shape.pts[0][1]);
  for (let i = 1; i < shape.pts.length; i++) ctx.lineTo(shape.pts[i][0], shape.pts[i][1]);
  ctx.closePath();
  ctx.fillStyle = rgba(col, state === "hovered" ? 0.2 : state === "selected" ? 0.16 : 0.07);
  ctx.fill();
  ctx.strokeStyle = rgba(col, state === "normal" ? 0.75 : 0.95);
  ctx.lineWidth = state === "normal" ? 1.2 : 2;
  if (p.c.approx) ctx.setLineDash([6, 4]);
  ctx.stroke();
  ctx.setLineDash([]);
}

function drawMarker(
  ctx: CanvasRenderingContext2D,
  pal: AtlasPalette,
  cx: number,
  cy: number,
  col: RGB,
  state: ClusterState,
) {
  const r = state === "normal" ? 4 : 5.5;
  if (state !== "normal") {
    const glow = ctx.createRadialGradient(cx, cy, 0, cx, cy, r * 3.2);
    glow.addColorStop(0, rgba(col, 0.4));
    glow.addColorStop(1, rgba(col, 0));
    ctx.fillStyle = glow;
    ctx.beginPath();
    ctx.arc(cx, cy, r * 3.2, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.beginPath();
  ctx.arc(cx, cy, r, 0, Math.PI * 2);
  ctx.fillStyle = rgba(col, 0.9);
  ctx.fill();
  ctx.strokeStyle = rgba(pal.ink, 0.8);
  ctx.lineWidth = 1;
  ctx.stroke();
}

function drawLabel(
  ctx: CanvasRenderingContext2D,
  scene: CoverageScene,
  labels: LabelPlacer,
  p: Placed,
) {
  const { shape, state, c } = p;
  const emphasis = state !== "normal";
  if (!emphasis && shape.kind === "dot" && scene.vp.ppd < 3) return;
  const pal = scene.palette;
  const color = p.selected
    ? rgba(pal.selectedLabel)
    : state === "hovered"
      ? rgba(pal.hoveredLabel)
      : rgba(pal.frameLabel, 0.95);
  const opts = {
    font: emphasis ? LABEL_FONT_EMPHASIS : LABEL_FONT,
    color,
    force: emphasis,
    bg: emphasis,
  };
  const text = clusterName(c);
  if (shape.kind === "poly" && shape.span >= INNER_LABEL_PX) {
    labels.place(ctx, text, shape.cx, shape.cy + 5, { ...opts, align: "center" });
  } else {
    const dx = shape.kind === "poly" ? shape.span / 2 + 6 : 9;
    labels.place(ctx, text, shape.cx + dx, shape.cy + 4, opts);
  }
}
