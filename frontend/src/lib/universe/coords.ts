// ── Universe coordinates ────────────────────────────────────────────────────
// The scene is in galactic coordinates with the Sun at the origin and one
// unit = one light year. The Milky Way's plane is the XZ plane, +Y is the
// north galactic pole, +X points at the Galactic Center (l = 0) and −Z at
// l = 90° (the direction the Sun orbits in).

export type Vec3 = readonly [number, number, number];

/** Radius of the sky globe, light years: where every target sits before it unfolds. */
export const R_G = 1000;
/** Distance from the Sun to the Galactic Center, light years. */
export const GC_DIST = 26_500;
/** Andromeda (M31), for steering the view at Local Group scales. */
export const M31 = { l: 121.174, b: -21.573, dist: 2.54e6 } as const;

const RAD = Math.PI / 180;

/** Unit vector toward galactic longitude l and latitude b (degrees). */
export function dir(l: number, b: number): Vec3 {
  const cl = Math.cos(l * RAD);
  const sl = Math.sin(l * RAD);
  const cb = Math.cos(b * RAD);
  return [cb * cl, Math.sin(b * RAD), -cb * sl];
}

/** Galactic l/b (degrees) of a direction (need not be normalised). */
export function lb(v: Vec3): { l: number; b: number } {
  const r = Math.hypot(v[0], v[1], v[2]) || 1;
  let l = Math.atan2(-v[2], v[0]) / RAD;
  if (l < 0) l += 360;
  return { l, b: Math.asin(Math.max(-1, Math.min(1, v[1] / r))) / RAD };
}

// J2000 equatorial → galactic rotation (Hipparcos, ESA 1997), the same matrix
// as internal/universe.Galactic.
export const EQ_TO_GAL = [
  [-0.0548755604, -0.8734370902, -0.4838350155],
  [0.4941094279, -0.44482963, 0.7469822445],
  [-0.867666149, -0.1980763734, 0.4559837762],
] as const;

/** Galactic l/b (degrees) of J2000 RA/Dec (degrees). */
export function eqToGal(ra: number, dec: number): { l: number; b: number } {
  const r = ra * RAD;
  const d = dec * RAD;
  const v = [Math.cos(d) * Math.cos(r), Math.cos(d) * Math.sin(r), Math.sin(d)];
  const g = EQ_TO_GAL.map((row) => row[0] * v[0] + row[1] * v[1] + row[2] * v[2]);
  let l = Math.atan2(g[1], g[0]) / RAD;
  if (l < 0) l += 360;
  return { l, b: Math.asin(Math.max(-1, Math.min(1, g[2]))) / RAD };
}

export function scale(v: Vec3, k: number): Vec3 {
  return [v[0] * k, v[1] * k, v[2] * k];
}

export function add(a: Vec3, b: Vec3): Vec3 {
  return [a[0] + b[0], a[1] + b[1], a[2] + b[2]];
}

export function dist3(a: Vec3, b: Vec3): number {
  return Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);
}

export function lerp3(a: Vec3, b: Vec3, t: number): Vec3 {
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
}

export const SUN: Vec3 = [0, 0, 0];
export const GC: Vec3 = scale(dir(0, 0), GC_DIST);
export const M31_POS: Vec3 = scale(dir(M31.l, M31.b), M31.dist);
/** Roughly the Local Group's middle: halfway between the Milky Way and M31. */
export const LOCAL_GROUP: Vec3 = lerp3(GC, M31_POS, 0.5);

/** A distance for people: "444 ly", "22 kly", "2.5 Mly", "1.1 Gly". */
export function formatLy(ly: number): string {
  if (!(ly > 0)) return "unknown";
  const units: [number, string][] = [
    [1e9, "Gly"],
    [1e6, "Mly"],
    [1e3, "kly"],
  ];
  for (const [f, u] of units) {
    if (ly >= f * 0.9995) return `${sig(ly / f)} ${u}`;
  }
  return `${sig(ly)} ly`;
}

/** Three significant figures at most, no trailing zeros: 2.54, 22, 444, 1340. */
function sig(x: number): string {
  if (x >= 100) return String(Math.round(x));
  return String(Number(x.toPrecision(x >= 10 ? 3 : 3)));
}
