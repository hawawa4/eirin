// ── Atlas scene: what's on screen, where, and what's under the pointer ──────

import type * as app from "$models/app";
import {
  footprintCorners,
  frameExtentDeg,
  pointInPolygon,
  polygonSpan,
  skyToPixel,
  type FrameSize,
} from "./footprint";
import type { SkyScene } from "./drawSky";
import { project } from "./projection";
import type { TileSet } from "../tiles/tileSet";

/** Footprints smaller than this (canvas px, long side) are drawn as markers instead. */
export const MIN_FOOTPRINT_PX = 6;
/** Pointer distance (px) from a frame centre that counts as hovering it. */
export const HIT_RADIUS_PX = 10;
/** Max frames whose size is requested per view change. */
const MAX_SIZE_REQUESTS = 400;

/** Everything the renderer and hit-tester need to know about the current state. */
export interface AtlasScene extends SkyScene {
  /** Frames passing the current filter. */
  frames: app.AtlasIndexEntry[];
  /** Frames whose picture is shown, in z-order (last = top). */
  shown: app.AtlasIndexEntry[];
  /** The other frames are outlined. */
  outlines: boolean;
  /** Frames a click would show now. */
  hovered: ReadonlySet<string>;
  /** A frame pointed at in the panel: outlined over everything. */
  pointed: string | null;
  size(path: string): FrameSize | undefined;
  preview(path: string): ImageBitmap | undefined;
  previewLoading(path: string): boolean;
  /** The tiles of a frame zoomed in past what its preview can show. */
  tiles(path: string): TileSet | undefined;
  /** Effective rotation (stored rotation + any user orientation fix). */
  rotation(entry: app.AtlasIndexEntry): number;
}

export type FrameShape =
  | { kind: "poly"; cx: number; cy: number; pts: [number, number][]; span: number }
  | { kind: "dot"; cx: number; cy: number };

/** Screen geometry for a frame: a footprint polygon when big enough, else a marker. */
export function frameShape(scene: AtlasScene, entry: app.AtlasIndexEntry): FrameShape | null {
  const c = project(scene.vp, entry.ra, entry.dec);
  if (!c) return null;
  const sz = scene.size(entry.nasPath);
  if (sz) {
    const pts = footprintCorners(scene.vp, entry, sz, scene.rotation(entry));
    if (pts) {
      const span = polygonSpan(pts);
      if (span >= MIN_FOOTPRINT_PX) return { kind: "poly", cx: c[0], cy: c[1], pts, span };
    }
  }
  return { kind: "dot", cx: c[0], cy: c[1] };
}

/** A frame's area on the sky (square arcsec); on screen it changes with the view. */
function skyArea(scene: AtlasScene, entry: app.AtlasIndexEntry): number {
  const sz = scene.size(entry.nasPath);
  return sz ? sz.width * sz.height * entry.pixelScale ** 2 : 0;
}

/** Dots this close (px) to the one pointed at are the same spot: two versions of one picture. */
const SAME_DOT_PX = 1;

/**
 * Every frame under (x, y): the shown ones first, topmost first, then the
 * others, smallest first. A marker (or a tiny footprint) counts within
 * HIT_RADIUS_PX of its centre, but only the nearest one. Unless `outlines`,
 * only shown frames count: the others can't be seen.
 */
export function framesAt(scene: AtlasScene, x: number, y: number): app.AtlasIndexEntry[] {
  const z = new Map(scene.shown.map((e, i) => [e.nasPath, i + 1]));
  const hits: { entry: app.AtlasIndexEntry; area: number }[] = [];
  const near: { entry: app.AtlasIndexEntry; d: number }[] = [];
  for (const entry of scene.outlines ? scene.frames : scene.shown) {
    const s = frameShape(scene, entry);
    if (!s) continue;
    if (s.kind === "poly" && pointInPolygon(x, y, s.pts)) {
      hits.push({ entry, area: skyArea(scene, entry) });
      continue;
    }
    const d = Math.hypot(x - s.cx, y - s.cy);
    if (d <= HIT_RADIUS_PX) near.push({ entry, d });
  }
  const nearest = Math.min(...near.map((n) => n.d));
  for (const n of near) if (n.d <= nearest + SAME_DOT_PX) hits.push({ entry: n.entry, area: 0 });
  return hits
    .sort(
      (a, b) =>
        (z.get(b.entry.nasPath) ?? 0) - (z.get(a.entry.nasPath) ?? 0) ||
        a.area - b.area ||
        b.entry.name.localeCompare(a.entry.name),
    )
    .map((h) => h.entry);
}

/** The frames that cover a point of the sky, in a fixed order (by object, then name). */
export function framesCovering(
  scene: Pick<AtlasScene, "frames" | "size" | "rotation">,
  ra: number,
  dec: number,
): app.AtlasIndexEntry[] {
  return scene.frames
    .filter((e) => {
      const sz = scene.size(e.nasPath);
      const p = sz && skyToPixel(e, scene.rotation(e), ra, dec);
      return !!p && Math.abs(p[0]) <= sz.width / 2 && Math.abs(p[1]) <= sz.height / 2;
    })
    .sort(
      (a, b) =>
        a.object.localeCompare(b.object, undefined, { numeric: true }) ||
        a.name.localeCompare(b.name, undefined, { numeric: true }),
    );
}

/**
 * Paths of frames near the viewport whose footprint would be visible
 * (≥ MIN_FOOTPRINT_PX) but whose pixel size isn't known yet, nearest-to-centre first.
 */
export function framesNeedingSize(scene: AtlasScene): string[] {
  const { vp } = scene;
  const margin = 200;
  const out: { path: string; d: number }[] = [];
  for (const entry of scene.frames) {
    if (scene.size(entry.nasPath)) continue;
    if (frameExtentDeg(entry, undefined) * vp.ppd < MIN_FOOTPRINT_PX) continue;
    const p = project(vp, entry.ra, entry.dec);
    if (!p) continue;
    const [x, y] = p;
    if (x < -margin || x > vp.w + margin || y < -margin || y > vp.h + margin) continue;
    out.push({ path: entry.nasPath, d: Math.hypot(x - vp.w / 2, y - vp.h / 2) });
  }
  out.sort((a, b) => a.d - b.d);
  return out.slice(0, MAX_SIZE_REQUESTS).map((o) => o.path);
}
