// ── Which pictures are shown on the Atlas ───────────────────────────────────
// The pictures drawn on the sky, in z-order, and the one whose details are
// open. Showing one never takes another away, so a mosaic is built by clicking
// its panels, and is only taken down on purpose (hide, showOnly, hideAll).
// Holds paths, not entries, so a library reload keeps it.

import { SvelteSet } from "svelte/reactivity";

export class ShownPictures {
  /** Shown pictures by path, z-order (last = top). */
  paths = $state.raw<string[]>([]);
  /** The picture whose details are open (it may be hidden). */
  selected = $state.raw<string | null>(null);

  /** Hidden one by one by the user: a click on what covers them leaves them hidden. */
  private readonly hidden = new SvelteSet<string>();
  /** What was shown before showAll, to go back to. */
  private before: string[] | null = null;

  has(path: string): boolean {
    return this.paths.includes(path);
  }

  /** Shows pictures on top of the rest, the last one topmost. */
  show(paths: string[]): void {
    for (const p of paths) this.hidden.delete(p);
    this.paths = [...this.paths.filter((p) => !paths.includes(p)), ...paths];
  }

  /** Shows a picture on top of the rest and opens its details. */
  pick(path: string): void {
    this.show([path]);
    this.selected = path;
  }

  showOnly(path: string): void {
    this.paths = [];
    this.pick(path);
  }

  hide(path: string): void {
    this.hidden.add(path);
    this.paths = this.paths.filter((p) => p !== path);
  }

  toBack(path: string): void {
    if (this.has(path)) this.paths = [path, ...this.paths.filter((p) => p !== path)];
  }

  hideAll(): void {
    this.paths = [];
    this.selected = null;
    this.hidden.clear();
    this.before = null;
  }

  /**
   * What a click on `at` (the pictures at one spot) shows: those not shown
   * yet, except ones the user hid while another still covers the spot.
   */
  shownByClick(at: string[]): string[] {
    const covered = at.some((p) => this.has(p));
    return at.filter((p) => !this.has(p) && !(covered && this.hidden.has(p)));
  }

  /** Shows all of `paths`, under what is shown already; showAll's undo is restore. */
  showAll(paths: string[]): void {
    this.before = this.paths;
    this.paths = [...paths.filter((p) => !this.has(p)), ...this.paths];
    this.selected = null;
  }

  /** Back to what was shown before showAll. */
  restore(): void {
    this.paths = this.before ?? [];
    this.before = null;
    this.selected = null;
  }

  /** Forgets pictures that no longer exist. */
  keep(known: ReadonlySet<string>): void {
    if (this.paths.some((p) => !known.has(p))) this.paths = this.paths.filter((p) => known.has(p));
    if (this.selected && !known.has(this.selected)) this.selected = null;
  }
}
