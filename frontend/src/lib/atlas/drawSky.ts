// ── The sky under every map ─────────────────────────────────────────────────
// The Sky Atlas and Coverage draw the same sky and differ only in what they put
// on it. Anything added to the sky goes here, so both views always have it.

import type * as app from "$models/app";
import type { Figures } from "./constellations";
import { drawGrid } from "./grid";
import { drawConstellationNames, drawConstellations, drawMilkyWay } from "./guides";
import { LabelPlacer } from "./labels";
import type { SkyCube } from "./milkyWay";
import { rgba, type AtlasPalette } from "./palette";
import type { Viewport } from "./projection";
import { drawBackground, drawCatalog, drawCompass, drawFocus } from "./sky";

/** What the sky itself needs to know; each view's scene extends it. */
export interface SkyScene {
  vp: Viewport;
  catalog: app.CatalogObject[];
  showLabels: boolean;
  /** Constellation figures and Milky Way to draw; null when off or not loaded yet. */
  figures: Figures | null;
  milkyWay: SkyCube | null;
  palette: AtlasPalette;
  /** Target ring after flying to a catalog object. */
  focus: { ra: number; dec: number } | null;
}

const labels = new LabelPlacer();

/**
 * Draws the sky with the view's own frames in the middle: over the guides and
 * the grid, under the catalog. `drawFrames` should `avoid()` the areas it covers,
 * so constellation names stay clear of them.
 */
export function drawSky(
  ctx: CanvasRenderingContext2D,
  scene: SkyScene,
  drawFrames: (labels: LabelPlacer) => void,
): void {
  const { vp, palette: pal } = scene;
  ctx.clearRect(0, 0, vp.w, vp.h);
  labels.reset(rgba(pal.ink, 0.82));
  drawBackground(ctx, vp, pal);
  if (scene.milkyWay) drawMilkyWay(ctx, vp, pal, scene.milkyWay);
  if (scene.figures) drawConstellations(ctx, vp, pal, scene.figures);
  drawGrid(ctx, vp, labels, scene.showLabels, pal);
  // Frame labels are placed before catalog labels so they win collisions —
  // the user's own data takes priority over background star/DSO names.
  drawFrames(labels);
  drawCatalog(ctx, vp, pal, labels, scene.catalog, scene.showLabels);
  // Constellation names take what space is left, and never cover a frame.
  if (scene.figures && scene.showLabels) {
    drawConstellationNames(ctx, vp, pal, labels, scene.figures);
  }
  drawFocus(ctx, vp, pal, scene.focus);
  drawCompass(ctx, vp, pal);
}
