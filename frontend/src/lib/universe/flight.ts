// ── Moving through the universe: the maths ──────────────────────────────────
// Pure: the camera's axes, the path of a flight from one place to another, and
// how fast the user moves. The camera rig (rig.ts) puts them together.

import { clamp, easeFactor } from "./zoom";
import type { Vec3 } from "./coords";

// ── Axes ────────────────────────────────────────────────────────────────────

/** The camera's offset direction from its focus point for a yaw/pitch. */
export function orbitDir(yaw: number, pitch: number): Vec3 {
  return [Math.cos(pitch) * Math.sin(yaw), Math.sin(pitch), Math.cos(pitch) * Math.cos(yaw)];
}

/** yaw/pitch whose orbit direction is v. */
export function anglesOf(v: Vec3): { yaw: number; pitch: number } {
  const r = Math.hypot(...v) || 1;
  return { yaw: Math.atan2(v[0], v[2]), pitch: Math.asin(clamp(v[1] / r, -1, 1)) };
}

export interface Axes {
  forward: Vec3;
  right: Vec3;
  /** Up on the screen (not the galactic north). */
  up: Vec3;
}

/** The directions the screen's axes point in for a yaw/pitch. */
export function axes(yaw: number, pitch: number): Axes {
  const sy = Math.sin(yaw);
  const cy = Math.cos(yaw);
  const sp = Math.sin(pitch);
  const cp = Math.cos(pitch);
  return {
    forward: [-cp * sy, -sp, -cp * cy],
    right: [cy, 0, -sy],
    up: [-sp * sy, cp, -sp * cy],
  };
}

// ── Flights ─────────────────────────────────────────────────────────────────
// Going far means zooming out, crossing over and zooming in again. The path is
// van Wijk & Nuij's ("Smooth and efficient zooming and panning", 2003): the
// shortest one as perceived on screen, so near hops and trips across half the
// universe both look steady.

const RHO = Math.SQRT2;

export interface ZoomPath {
  /** Perceived length: how long the flight should feel. */
  length: number;
  /** At fraction s of the path: how much of the distance is covered, and the view's width. */
  at: (s: number) => { along: number; width: number };
}

/** The path from a view `w0` wide to one `w1` wide whose centre is `dist` away. */
export function zoomPath(dist: number, w0: number, w1: number): ZoomPath {
  if (dist < Math.min(w0, w1) * 1e-3) {
    const k = Math.log(w1 / w0);
    return {
      length: Math.abs(k) / RHO,
      at: (s) => ({ along: s, width: w0 * Math.exp(k * s) }),
    };
  }
  const r2 = RHO * RHO;
  const b = (w: number, sign: number) =>
    (w1 * w1 - w0 * w0 + sign * r2 * r2 * dist * dist) / (2 * w * r2 * dist);
  const ra = -Math.asinh(b(w0, 1));
  const rb = -Math.asinh(b(w1, -1));
  const length = (rb - ra) / RHO;
  return {
    length,
    at: (s) => {
      const x = RHO * length * s;
      const c = Math.cosh(x + ra);
      return {
        along: s >= 1 ? 1 : clamp(((w0 / r2) * Math.sinh(x)) / c / dist, 0, 1),
        width: (w0 * Math.cosh(ra)) / c,
      };
    },
  };
}

/** Seconds a flight of a perceived length takes. */
export function flightSeconds(length: number): number {
  return clamp(0.7 + 0.2 * length, 0.8, 3.6);
}

export function easeInOut(s: number): number {
  return s < 0.5 ? 4 * s * s * s : 1 - Math.pow(-2 * s + 2, 3) / 2;
}

// ── Moving by hand ──────────────────────────────────────────────────────────

/** Where the user is steering: each −1 … 1. */
export interface Steer {
  /** + right. */
  x: number;
  /** + up, toward the galactic north. */
  y: number;
  /** + forward, the way the camera looks. */
  z: number;
  /** Warp: keeps getting faster while held. */
  boost: boolean;
}

export const NO_STEER: Steer = { x: 0, y: 0, z: 0, boost: false };

/** Speed in half view heights a second: moving always looks as fast, at any scale. */
const CRUISE = 1;
/** Warp starts at this many times the cruising speed… */
const WARP_MIN = 3;
/** …and grows by e^this every second, */
const WARP_GROWTH = 1.7;
/** up to this many times. */
const WARP_MAX = 1e6;
/** Warp covers at most this share of the way to the nearest target a second. */
const WARP_APPROACH = 1.2;
/** How fast the speed follows the keys, and how it glides once let go. */
const ACCEL = 6;
const GLIDE = 4;

/** Velocity from what the user holds, with inertia and warp. */
export class Thruster {
  /** Velocity in the camera's directions, as a share of the full speed. */
  private v: [number, number, number] = [0, 0, 0];
  /** How many times the cruising speed. */
  private warp = 1;

  get moving(): boolean {
    return this.v.some((c) => c !== 0);
  }

  stop() {
    this.v = [0, 0, 0];
    this.warp = 1;
  }

  /**
   * One frame: returns the velocity in light years a second.
   * `clearance` is how far the nearest target is: warp slows down for it, so
   * nothing is overshot, and picks up again once past.
   */
  step(dt: number, steer: Steer, a: Axes, half: number, clearance: number): Vec3 {
    const len = Math.hypot(steer.x, steer.y, steer.z);
    const goal = len > 0 ? [steer.x / len, steer.y / len, steer.z / len] : [0, 0, 0];
    const k = easeFactor(dt, len > 0 ? ACCEL : GLIDE);
    this.v = this.v.map((c, i) => c + (goal[i] - c) * k) as [number, number, number];
    if (len === 0 && Math.hypot(...this.v) < 0.01) {
      this.stop();
      return [0, 0, 0];
    }

    if (steer.boost && len > 0) {
      const cap = Math.max(WARP_MIN, (WARP_APPROACH * clearance) / (CRUISE * half));
      const grown = Math.max(this.warp, WARP_MIN) * Math.exp(WARP_GROWTH * dt);
      this.warp = Math.min(grown, cap, WARP_MAX);
    } else {
      this.warp = Math.max(1, Math.exp(Math.log(this.warp) * (1 - easeFactor(dt, GLIDE))));
      if (this.warp < 1.01) this.warp = 1;
    }

    const speed = CRUISE * half * this.warp;
    const [x, y, z] = this.v;
    return [
      (a.right[0] * x + a.forward[0] * z) * speed,
      (a.right[1] * x + a.forward[1] * z + y) * speed,
      (a.right[2] * x + a.forward[2] * z) * speed,
    ];
  }
}
