import type * as app from "$models/app";

/**
 * Only finished pictures can go in the public gallery. A frame that is already
 * public always qualifies, so it can be unmarked even if it stopped being a
 * finished picture (e.g. its type was changed to stacked).
 */
export function canBePublic(frameType: string, isPublic = false): boolean {
  return isPublic || frameType === "processed" || frameType === "image";
}

/** The frames among `paths` that can go in the public gallery. */
export function publishable(
  paths: readonly string[],
  byPath: ReadonlyMap<string, app.LibraryFrame>,
): app.LibraryFrame[] {
  const out: app.LibraryFrame[] = [];
  for (const p of paths) {
    const f = byPath.get(p);
    if (f && canBePublic(f.frameType, f.isPublic) && !f.isRejected) out.push(f);
  }
  return out;
}

/** The other file of a final image's picture ("" when it has none). */
export function partnerPath(f: app.LibraryFrame): string {
  const other = f.nasPath === f.imgPath ? f.hqPath : f.imgPath;
  return other && other !== f.nasPath ? other : "";
}

/**
 * The two files among `paths` that can be linked by hand: exactly one processed
 * FITS and one PNG/JPEG/TIFF image. Null for any other selection.
 */
export function linkablePair(
  paths: readonly string[],
  byPath: ReadonlyMap<string, app.LibraryFrame>,
): { proc: app.LibraryFrame; img: app.LibraryFrame } | null {
  if (paths.length !== 2) return null;
  const [a, b] = paths.map((p) => byPath.get(p));
  if (!a || !b || a.isRejected || b.isRejected) return null;
  const proc = [a, b].find((f) => f.frameType === "processed");
  const img = [a, b].find((f) => f.frameType === "image");
  return proc && img ? { proc, img } : null;
}
