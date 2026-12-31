// ── A picture's tiles ───────────────────────────────────────────────────────
// Loads the tiles a view asks for and keeps the most recent ones. The view
// draws its ordinary preview first and these over it, so a tile that hasn't
// arrived only leaves its patch less sharp.

import {
  drawPlan,
  tileKey,
  tileLevel,
  tileRect,
  tilesIn,
  type Rect,
  type TileAt,
  type TileInfo,
} from "./pyramid";

const INFO_ROUTE = "/eirin/tiles";
const TILE_ROUTE = "/eirin/tile";

/** Tiles fetched at once: fewer than a browser's connections to one server. */
const MAX_CONCURRENT = 4;
/** Tiles kept beyond the ones in view (1 MB each once decoded). */
const SPARE_TILES = 96;
/** Pause before asking again for tiles still being made; the backend waits too. */
const RETRY_MS = 500;
/** Times in a row the tiles may turn out to be gone before giving up on them. */
const MAX_REVIVALS = 3;

export class TileSet {
  /** The picture's tiles, once they can be fetched. */
  private info: TileInfo | null = null;
  /** The picture turned out to have none: its preview goes up to its full size. */
  private plain = false;
  private opened = false;
  private revivals = 0;
  private version = "";
  private readonly bitmaps = new Map<string, ImageBitmap>(); // last = most recently used
  private readonly loads = new Map<string, AbortController>();
  private readonly failed = new Set<string>();
  private wanted: TileAt[] = [];
  private readonly life = new AbortController();

  constructor(
    readonly path: string,
    private readonly stretch: number,
    /** Something new to draw, or `untiled` or `size` changed. */
    private readonly onChange: () => void,
  ) {}

  /** Known to have no tiles: show the native preview instead. */
  get untiled(): boolean {
    return this.plain;
  }

  /** The picture's full size, once known to be tiled. */
  get size(): { width: number; height: number } | null {
    return this.info && { width: this.info.width, height: this.info.height };
  }

  /** Asks the backend about the tiles (they are made the first time). */
  open(): void {
    if (this.opened) return;
    this.opened = true;
    void this.fetchInfo();
  }

  /**
   * Fetches what a view needs: the part `view` of the picture, given in
   * fractions of its size, drawn at `scale` device pixels per full-size pixel
   * (given that size). Tiles no longer in view are dropped from the queue.
   */
  want(view: Rect, scale: (width: number) => number): void {
    if (!this.info) return;
    const { width, height } = this.info;
    const z = tileLevel(this.info, scale(width));
    this.wanted = tilesIn(this.info, z, {
      x: view.x * width,
      y: view.y * height,
      w: view.w * width,
      h: view.h * height,
    });
    const keep = new Set(this.wanted.map(tileKey));
    for (const [key, ctrl] of this.loads) {
      if (keep.has(key)) continue;
      ctrl.abort();
      this.loads.delete(key);
    }
    this.pump();
    this.trim(keep);
  }

  /** Nothing is in view: stops loading. */
  rest(): void {
    this.wanted = [];
    for (const ctrl of this.loads.values()) ctrl.abort();
    this.loads.clear();
  }

  /** Calls `draw` for each tile to draw, coarse ones first, with the part of the picture (in fractions) it covers. */
  draw(draw: (bmp: ImageBitmap, part: Rect) => void): void {
    const info = this.info;
    if (!info) return;
    for (const t of drawPlan(info, this.wanted, (k) => this.bitmaps.has(k))) {
      const r = tileRect(info, t);
      draw(this.bitmaps.get(tileKey(t))!, {
        x: r.x / info.width,
        y: r.y / info.height,
        w: r.w / info.width,
        h: r.h / info.height,
      });
    }
  }

  dispose(): void {
    this.life.abort();
    this.rest();
    this.clear();
    this.info = null;
  }

  private clear(): void {
    for (const bmp of this.bitmaps.values()) bmp.close();
    this.bitmaps.clear();
    this.failed.clear();
  }

  private query(extra: Record<string, string> = {}): string {
    return new URLSearchParams({
      path: this.path,
      stretch: String(this.stretch),
      ...extra,
    }).toString();
  }

  /** The tiles are gone (the file changed, or the cache dropped them): asks about them again. */
  private revive(): void {
    this.rest();
    this.info = null;
    if (++this.revivals > MAX_REVIVALS) {
      this.plain = true;
      this.onChange();
    } else {
      void this.fetchInfo();
    }
  }

  private async fetchInfo(): Promise<void> {
    const { signal } = this.life;
    try {
      for (;;) {
        const res = await fetch(`${INFO_ROUTE}?${this.query()}`, { signal });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const info = (await res.json()) as TileInfo;
        if (signal.aborted) return;
        if (!info.tiled) this.plain = true;
        else if (info.ready) this.use(info);
        if (this.plain || this.info) break;
        await new Promise((r) => setTimeout(r, RETRY_MS));
      }
    } catch {
      if (signal.aborted) return;
      this.plain = true; // the capped preview is still better than nothing
    }
    this.onChange();
  }

  private use(info: TileInfo): void {
    if (info.version !== this.version) this.clear(); // tiles of an older file
    this.version = info.version;
    this.info = info;
  }

  private pump(): void {
    for (const t of this.wanted) {
      if (this.loads.size >= MAX_CONCURRENT) return;
      const key = tileKey(t);
      const have = this.bitmaps.get(key);
      if (have) {
        this.bitmaps.delete(key); // now the most recently used
        this.bitmaps.set(key, have);
      } else if (!this.loads.has(key) && !this.failed.has(key)) {
        void this.load(t, key);
      }
    }
  }

  private async load(t: TileAt, key: string): Promise<void> {
    const ctrl = new AbortController();
    this.loads.set(key, ctrl);
    const info = this.info!;
    const url = `${TILE_ROUTE}?${this.query({
      v: info.version,
      z: String(t.z),
      x: String(t.x),
      y: String(t.y),
    })}`;
    try {
      const res = await fetch(url, { signal: ctrl.signal });
      if (res.status === 410) {
        if (this.info === info) this.revive();
        return;
      }
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const bmp = await createImageBitmap(await res.blob());
      if (ctrl.signal.aborted) {
        bmp.close();
        return;
      }
      this.bitmaps.set(key, bmp);
      this.revivals = 0;
    } catch {
      if (ctrl.signal.aborted) return;
      this.failed.add(key);
    }
    this.loads.delete(key);
    this.pump();
    this.onChange();
  }

  private trim(keep: Set<string>): void {
    let spare = 0;
    for (const key of this.bitmaps.keys()) if (!keep.has(key)) spare++;
    for (const [key, bmp] of this.bitmaps) {
      if (spare <= SPARE_TILES) break;
      if (keep.has(key)) continue;
      bmp.close();
      this.bitmaps.delete(key);
      spare--;
    }
  }
}
