// ── Pictures: a processed FITS and its PNG/JPEG/TIFF export ─────────────────
// A finished picture is up to two files: the export (light, shown by default)
// and the processed FITS (full dynamic range, "high quality"). Either may be
// missing. Views show the one the user asked for and fall back to the other;
// asking for high quality where there is none gets a small warning.

export interface PictureFiles {
  /** The PNG/JPEG/TIFF export; empty when the picture has none. */
  imgPath?: string;
  /** The processed FITS; empty when the picture has none. */
  hqPath?: string;
}

export interface ShownFile {
  /** The file to display. */
  path: string;
  /** It is the high quality (FITS) one. */
  hq: boolean;
  /** A warning when high quality was asked for and the picture has none ("" otherwise). */
  warning: string;
}

/** Which file of `p` to show, given whether high quality is wanted. */
export function pictureFile(p: PictureFiles, wantHq: boolean): ShownFile {
  const img = p.imgPath ?? "";
  const hq = p.hqPath ?? "";
  if (wantHq) {
    if (hq) return { path: hq, hq: true, warning: "" };
    return { path: img, hq: false, warning: "No high quality file available" };
  }
  if (img) return { path: img, hq: false, warning: "" };
  // Only a FITS: it is all there is to show, nothing to warn about.
  return { path: hq, hq: true, warning: "" };
}

/** True when the picture has both files, so the toggle changes something for it. */
export function hasBoth(p: PictureFiles): boolean {
  return !!p.imgPath && !!p.hqPath;
}
