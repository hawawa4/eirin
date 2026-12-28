// ── Sky guides: Milky Way and constellations on the canvas ──────────────────
// Both are drawn right over the background, so the grid, the pictures and the
// catalog stay on top. The data is shared with the Universe view and loaded
// only when a guide is switched on.

import { buildFigures, eachName, traceFigures, traceStars, type Figures } from "./constellations";
import { LABEL_FONT_SMALL, type LabelPlacer } from "./labels";
import { bandOpacity, buildSkyCube, paintBand, sampleStep, type SkyCube } from "./milkyWay";
import { rgba, type AtlasPalette, type RGB } from "./palette";
import type { Viewport } from "./projection";

const BAND_ALPHA = 0.3;
const BAND_CONTRAST = 1.5;
const LINE_ALPHA = 0.42;
const STAR_ALPHA = 0.8;
const NAME_ALPHA = 0.9;
/** Where a name may go when its place is taken: a line up or down at most. */
const NAME_SHIFTS = [0, -20, 20, -38, 38];

export async function loadFigures(): Promise<Figures> {
  const { default: data } = await import("../universe/data/constellations.json");
  return buildFigures(data);
}

export async function loadMilkyWay(): Promise<SkyCube> {
  const { default: url } = await import("../universe/data/milkyway.png");
  const img = new Image();
  img.src = url;
  await img.decode();
  const { naturalWidth: w, naturalHeight: h } = img;
  const canvas = document.createElement("canvas");
  canvas.width = w;
  canvas.height = h;
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) throw new Error("no canvas");
  ctx.drawImage(img, 0, 0);
  const pixels = ctx.getImageData(0, 0, w, h).data;
  const data = new Uint8Array(w * h);
  // The map lifts the faint outer levels; here the bright core should lead.
  for (let i = 0; i < data.length; i++) data[i] = 255 * (pixels[4 * i] / 255) ** BAND_CONTRAST;
  return buildSkyCube({ data, w, h });
}

// The band is painted small and stretched over the canvas. Kept between
// redraws: hovering a picture doesn't move the sky.
let buffer: CanvasRenderingContext2D | null = null;
let image: ImageData | null = null;
let imageColor: RGB | null = null;
let painted: { vp: Viewport; cube: SkyCube; max: number } | null = null;

function sameView(a: Viewport, b: Viewport): boolean {
  return a.ra === b.ra && a.dec === b.dec && a.ppd === b.ppd && a.w === b.w && a.h === b.h;
}

export function drawMilkyWay(
  ctx: CanvasRenderingContext2D,
  vp: Viewport,
  pal: AtlasPalette,
  cube: SkyCube,
): void {
  const alpha = BAND_ALPHA * bandOpacity(vp.ppd);
  if (alpha <= 0) return;
  const step = sampleStep(vp.ppd);
  const cols = Math.ceil(vp.w / step);
  const rows = Math.ceil(vp.h / step);
  buffer ??= document.createElement("canvas").getContext("2d", { willReadFrequently: true });
  if (!buffer || cols === 0 || rows === 0) return;

  if (image?.width !== cols || image.height !== rows || imageColor !== pal.milkyWay) {
    buffer.canvas.width = cols;
    buffer.canvas.height = rows;
    image = buffer.createImageData(cols, rows);
    imageColor = pal.milkyWay;
    const [r, g, b] = imageColor;
    for (let i = 0; i < image.data.length; i += 4) {
      image.data[i] = r;
      image.data[i + 1] = g;
      image.data[i + 2] = b;
    }
    painted = null;
  }
  if (!painted || painted.cube !== cube || !sameView(painted.vp, vp)) {
    const max = paintBand(image.data, cols, rows, step, vp, cube);
    buffer.putImageData(image, 0, 0);
    painted = { vp, cube, max };
  }
  if (painted.max < 1) return;

  ctx.save();
  ctx.globalAlpha = alpha;
  ctx.imageSmoothingEnabled = true;
  ctx.drawImage(buffer.canvas, 0, 0, cols * step, rows * step);
  ctx.restore();
}

export function drawConstellations(
  ctx: CanvasRenderingContext2D,
  vp: Viewport,
  pal: AtlasPalette,
  figures: Figures,
): void {
  ctx.save();
  ctx.strokeStyle = rgba(pal.constellation, LINE_ALPHA);
  ctx.lineWidth = 1;
  ctx.lineCap = "round";
  ctx.beginPath();
  traceFigures(ctx, vp, figures.segments);
  ctx.stroke();
  ctx.fillStyle = rgba(pal.constellation, STAR_ALPHA);
  ctx.beginPath();
  traceStars(ctx, vp, figures.stars, 1.4);
  ctx.fill();
  ctx.restore();
}

export function drawConstellationNames(
  ctx: CanvasRenderingContext2D,
  vp: Viewport,
  pal: AtlasPalette,
  labels: LabelPlacer,
  figures: Figures,
): void {
  const color = rgba(pal.constellation, NAME_ALPHA);
  const opts = { font: LABEL_FONT_SMALL, color, align: "center", quiet: true } as const;
  eachName(vp, figures.names, (text, x, y) => {
    for (const dy of NAME_SHIFTS) if (labels.place(ctx, text, x, y + dy, opts)) return;
  });
}
