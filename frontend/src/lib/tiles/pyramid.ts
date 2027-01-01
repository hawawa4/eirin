// ── Tile pyramid ────────────────────────────────────────────────────────────
// Pictures larger than their preview (FITS 4096 px, rasters 8192) come cut into tiles
// (internal/previews/tiles.go), so zooming in fetches only what is on screen.
// Level 0 is the full size, each next one half of it. Rectangles here are in
// full-size picture pixels, whatever the level.

/** What the backend says about a picture's tiles (previews.TileInfo). */
export interface TileInfo {
  tiled: boolean;
  ready: boolean;
  width: number;
  height: number;
  tile: number;
  levels: number;
  version: string;
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface TileAt {
  z: number;
  x: number;
  y: number;
}

export function tileKey(t: TileAt): string {
  return `${t.z}/${t.x}/${t.y}`;
}

/**
 * The level to show at `scale` device pixels per full-size pixel: the smallest
 * one that is still sharp.
 */
export function tileLevel(info: TileInfo, scale: number): number {
  if (!(scale > 0)) return info.levels - 1;
  const z = Math.floor(Math.log2(1 / scale) + 1e-6);
  return Math.min(info.levels - 1, Math.max(0, z));
}

/** The part of the picture tile `t` covers. */
export function tileRect(info: TileInfo, t: TileAt): Rect {
  const side = info.tile * 2 ** t.z;
  const x = t.x * side;
  const y = t.y * side;
  return { x, y, w: Math.min(side, info.width - x), h: Math.min(side, info.height - y) };
}

/** The tiles of level `z` that `view` touches, nearest its middle first. */
export function tilesIn(info: TileInfo, z: number, view: Rect): TileAt[] {
  const side = info.tile * 2 ** z;
  const x0 = Math.max(0, Math.floor(view.x / side));
  const y0 = Math.max(0, Math.floor(view.y / side));
  const x1 = Math.ceil(Math.min(info.width, view.x + view.w) / side);
  const y1 = Math.ceil(Math.min(info.height, view.y + view.h) / side);
  const out: TileAt[] = [];
  for (let y = y0; y < y1; y++) for (let x = x0; x < x1; x++) out.push({ z, x, y });
  const cx = (view.x + view.w / 2) / side - 0.5;
  const cy = (view.y + view.h / 2) / side - 0.5;
  const d = (t: TileAt) => Math.hypot(t.x - cx, t.y - cy);
  return out.sort((a, b) => d(a) - d(b));
}

/**
 * What to draw for `wanted` with the tiles at hand, in drawing order: the
 * wanted ones that have loaded, over the nearest coarser ones for the rest.
 */
export function drawPlan(
  info: TileInfo,
  wanted: readonly TileAt[],
  has: (key: string) => boolean,
): TileAt[] {
  const under = new Map<string, TileAt>();
  const ready: TileAt[] = [];
  for (const t of wanted) {
    if (has(tileKey(t))) {
      ready.push(t);
      continue;
    }
    for (let up = 1; t.z + up < info.levels; up++) {
      const p = { z: t.z + up, x: t.x >> up, y: t.y >> up };
      if (has(tileKey(p))) {
        under.set(tileKey(p), p);
        break;
      }
    }
  }
  return [...[...under.values()].sort((a, b) => b.z - a.z), ...ready];
}
