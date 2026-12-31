// ── The Milky Way to scale ──────────────────────────────────────────────────
// A procedural cloud of ~50k points: six schematic logarithmic spiral arms
// (12° pitch; where they cross the Sun–Galactic Center line roughly after
// Reid et al. 2019, ApJ 885, 131) with pink star-forming knots, a smooth
// exponential disc, and a warm bar and bulge. A seeded random generator makes
// it the same on every load. Points are sized in light years, so up close
// they spread into a field of dots, capped at a few pixels.

import * as THREE from "three";
import { GC } from "../coords";
import { POINT_SPRITE, lightMaterial, type SharedUniforms } from "../shaders";
import { logStep } from "../zoom";
import { disposeTree, type FrameState, type Layer } from "./types";

const KPC = 3261.56; // light years

/** Deterministic PRNG (mulberry32). */
export function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function gauss(r: () => number): number {
  return Math.sqrt(-2 * Math.log(r() + 1e-12)) * Math.cos(2 * Math.PI * r());
}

/**
 * A point in the galactic plane at galactocentric radius R and azimuth phi
 * (radians, 0 = toward the Sun, growing in the direction of rotation), height y.
 */
function galacto(R: number, phi: number, y: number): [number, number, number] {
  return [GC[0] - R * Math.cos(phi), y, GC[2] - R * Math.sin(phi)];
}

interface Arm {
  /** Radius (kpc) where the arm crosses the line from the Galactic Center through the Sun. */
  r0: number;
  /** Azimuth range (degrees) the arm is drawn over. */
  from: number;
  to: number;
  n: number;
}

const ARMS: Arm[] = [
  { r0: 4.0, from: -200, to: 160, n: 6000 }, // Norma–Outer
  { r0: 5.0, from: -200, to: 170, n: 6500 }, // Scutum–Centaurus
  { r0: 6.6, from: -190, to: 150, n: 6500 }, // Sagittarius–Carina
  { r0: 8.3, from: -45, to: 30, n: 2200 }, // Local (Orion) spur
  { r0: 10.0, from: -170, to: 140, n: 6500 }, // Perseus
  { r0: 13.5, from: -120, to: 110, n: 5000 }, // Outer
];
const PITCH = Math.tan((12 * Math.PI) / 180);

export interface Cloud {
  pos: Float32Array;
  color: Float32Array;
  size: Float32Array;
}

/** Builds the point cloud. */
export function buildGalaxy(seed = 20191210): Cloud {
  const r = rng(seed);
  const pos: number[] = [];
  const color: number[] = [];
  const size: number[] = [];
  const add = (p: number[], c: number[], s: number) => {
    pos.push(p[0], p[1], p[2]);
    color.push(c[0], c[1], c[2]);
    size.push(s);
  };

  // Spiral arms; radius shrinks along the rotation (trailing arms).
  for (const arm of ARMS) {
    for (let i = 0; i < arm.n; i++) {
      const phiDeg = arm.from + (arm.to - arm.from) * r();
      const phi = (phiDeg * Math.PI) / 180;
      const R = arm.r0 * KPC * Math.exp(-phi * PITCH) + gauss(r) * 0.22 * KPC;
      if (R < 3.2 * KPC || R > 17 * KPC) continue;
      const hii = r() < 0.045;
      const y = gauss(r) * (hii ? 120 : 280);
      const b = 0.75 + 0.25 * r();
      if (hii) add(galacto(R, phi, y), [1.0 * b, 0.42 * b, 0.62 * b], 260);
      else add(galacto(R, phi, y), [0.62 * b, 0.74 * b, 1.0 * b], 420);
    }
  }

  // Smooth exponential disc (surface density ∝ e^(−R/h): R ~ Gamma(2, h)).
  const h = 2.6 * KPC;
  for (let i = 0; i < 12_000; i++) {
    const R = -h * Math.log((r() + 1e-9) * (r() + 1e-9));
    if (R > 16 * KPC) continue;
    const phi = r() * Math.PI * 2;
    const b = 0.5 + 0.3 * r();
    add(galacto(R, phi, gauss(r) * 450), [1.0 * b, 0.9 * b, 0.76 * b], 520);
  }

  // Bar, its near end at positive galactic longitude (~27° to the Sun–GC line).
  const barAng = (27 * Math.PI) / 180;
  const ax = [-Math.cos(barAng), -Math.sin(barAng)];
  for (let i = 0; i < 3000; i++) {
    const s = (r() * 2 - 1) * 4.6 * KPC * Math.sqrt(r());
    const w = gauss(r) * 0.55 * KPC;
    const x = GC[0] + ax[0] * s - ax[1] * w;
    const z = GC[2] + ax[1] * s + ax[0] * w;
    const b = 0.7 + 0.3 * r();
    add([x, gauss(r) * 0.35 * KPC, z], [1.0 * b, 0.78 * b, 0.52 * b], 480);
  }

  // Bulge.
  for (let i = 0; i < 4000; i++) {
    const b = 0.75 + 0.25 * r();
    add(
      [GC[0] + gauss(r) * 0.85 * KPC, gauss(r) * 0.6 * KPC, GC[2] + gauss(r) * 0.85 * KPC],
      [1.0 * b, 0.76 * b, 0.48 * b],
      520,
    );
  }

  return {
    pos: new Float32Array(pos),
    color: new Float32Array(color),
    size: new Float32Array(size),
  };
}

const VERT = /* glsl */ `
attribute vec3 aColor;
attribute float aSize;
uniform float uOpacity;
varying vec3 vColor;
varying float vAlpha;
void main() {
  vec4 mv = modelViewMatrix * vec4(position, 1.0);
  gl_Position = projectionMatrix * mv;
  float px = aSize * uPxPerUnit / max(-mv.z, 1.0);
  // Below a pixel, keep the dot at a pixel and dim it instead, so the cloud
  // keeps its overall brightness without shimmering.
  float capped = min(px, 7.0 * uDpr);
  gl_PointSize = max(capped, 1.0);
  vAlpha = uOpacity * min(1.0, px * px) * 0.24;
  vColor = aColor;
}
`;

const FRAG = /* glsl */ `
${POINT_SPRITE}
varying vec3 vColor;
varying float vAlpha;
void main() {
  gl_FragColor = vec4(themed(vColor) * sprite() * vAlpha, 1.0);
}
`;

export class DiscLayer implements Layer {
  readonly object: THREE.Points;
  private readonly mat: THREE.ShaderMaterial;

  constructor(shared: SharedUniforms) {
    const c = buildGalaxy();
    const g = new THREE.BufferGeometry();
    g.setAttribute("position", new THREE.BufferAttribute(c.pos, 3));
    g.setAttribute("aColor", new THREE.BufferAttribute(c.color, 3));
    g.setAttribute("aSize", new THREE.BufferAttribute(c.size, 1));
    this.mat = lightMaterial(shared, {
      vertexShader: VERT,
      fragmentShader: FRAG,
      uniforms: { uOpacity: { value: 0 } },
    });
    this.object = new THREE.Points(g, this.mat);
    this.object.frustumCulled = false;
  }

  update(f: FrameState) {
    // Around the Sun it would only clutter: from ~1 kly across, full by ~28.
    // Someone flying about always sees the galaxy they are in, or left.
    const near = logStep(500, 14_000, f.half);
    const o = f.layers.milkyWay ? f.t * (near + (1 - near) * f.adrift) : 0;
    this.mat.uniforms.uOpacity.value = o;
    this.object.visible = o > 0.003;
  }

  dispose() {
    disposeTree(this.object);
  }
}
