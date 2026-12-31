// ── Deep zoom ───────────────────────────────────────────────────────────────
// Tiles for the overlaid frames that are zoomed in past the largest preview
// level (lib/tiles). A frame keeps its 4096 px preview underneath; only a
// picture without tiles gets its native preview instead.

import { stretchFor } from "../images";
import { TileSet } from "../tiles/tileSet";
import type { Rect } from "../tiles/pyramid";

/** Frames whose tiles are loaded at once (the ones nearest the view's middle). */
const MAX_FRAMES = 3;

/** A frame zoomed in past its preview, in priority order. */
export interface DeepTarget {
  /** The frame (AtlasIndexEntry.nasPath). */
  frame: string;
  /** The file of it on show. */
  file: string;
  /** The part of the picture in view, in fractions of its size. */
  view: Rect;
  /** Its width on screen, in device pixels. */
  width: number;
}

export class DeepZoom {
  private readonly sets = new Map<string, TileSet>(); // by frame

  constructor(private readonly onChange: () => void) {}

  get(frame: string): TileSet | undefined {
    return this.sets.get(frame);
  }

  /** `file` is known to have no tiles. */
  untiled(frame: string, file: string): boolean {
    const set = this.sets.get(frame);
    return set?.path === file && set.untiled;
  }

  sync(targets: DeepTarget[]): void {
    const wanted = new Map(targets.slice(0, MAX_FRAMES).map((t) => [t.frame, t]));
    for (const [frame, set] of this.sets) {
      if (wanted.get(frame)?.file !== set.path) {
        set.dispose();
        this.sets.delete(frame);
      }
    }
    for (const t of wanted.values()) {
      let set = this.sets.get(t.frame);
      if (!set) {
        // Finished pictures are shown as they are.
        set = new TileSet(t.file, stretchFor("processed"), this.onChange);
        this.sets.set(t.frame, set);
        set.open();
      }
      set.want(t.view, (width) => t.width / width);
    }
  }

  clear(): void {
    this.sync([]);
  }
}
