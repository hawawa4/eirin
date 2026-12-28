// ── Unit vectors for the sky guides ─────────────────────────────────────────
// The constellations and the Milky Way are drawn from J2000 equatorial unit
// vectors: x toward RA 0h, y toward RA 6h, z toward the north pole. Turning a
// view into three axes once per redraw replaces the trigonometry per point.

import { EQ_TO_GAL, type Vec3 } from "../universe/coords";
import { DEG, type Viewport } from "./projection";

/** Unit vector of J2000 RA/Dec (degrees). */
export function eqVector(ra: number, dec: number): Vec3 {
  const c = Math.cos(dec * DEG);
  return [c * Math.cos(ra * DEG), c * Math.sin(ra * DEG), Math.sin(dec * DEG)];
}

/** Equatorial unit vector of galactic l/b (degrees). */
export function galacticToEqVector(l: number, b: number): Vec3 {
  const [x, y, z] = eqVector(l, b); // the same spherical formula, in galactic axes
  const m = EQ_TO_GAL;
  // The rotation's inverse is its transpose.
  return [
    m[0][0] * x + m[1][0] * y + m[2][0] * z,
    m[0][1] * x + m[1][1] * y + m[2][1] * z,
    m[0][2] * x + m[1][2] * y + m[2][2] * z,
  ];
}

/** The view's axes: `f` toward its centre, `e` and `n` toward East and North there. */
export interface ViewAxes {
  f: Vec3;
  e: Vec3;
  n: Vec3;
}

export function viewAxes(vp: Viewport): ViewAxes {
  const sr = Math.sin(vp.ra * DEG);
  const cr = Math.cos(vp.ra * DEG);
  const sd = Math.sin(vp.dec * DEG);
  const cd = Math.cos(vp.dec * DEG);
  return {
    f: [cd * cr, cd * sr, sd],
    e: [-sr, cr, 0],
    n: [-sd * cr, -sd * sr, cd],
  };
}

/** Cosine of the angle from the view's centre to its corners. */
export function cornerCos(vp: Viewport): number {
  const tan = (Math.hypot(vp.w, vp.h) / 2 / vp.ppd) * DEG;
  return 1 / Math.sqrt(1 + tan * tan);
}
