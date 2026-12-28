// ── The sky globe ───────────────────────────────────────────────────────────
// A sphere of radius R_G around the Sun with the Milky Way's band, a galactic
// grid, the celestial equator and the constellations painted on it. From the
// inside it is the night sky; from outside, a globe whose far side is dimmed
// and whose rim glows. It fades away as the targets unfold.

import * as THREE from "three";
import { R_G, dir, eqToGal, type Vec3 } from "../coords";
import {
  SegmentBuilder,
  fresnelMaterial,
  lightMaterial,
  lineMaterial,
  type FresnelMaterial,
  type LineMaterial,
  type SharedUniforms,
} from "../shaders";
import { smoothstep } from "../zoom";
import { disposeTree, type FrameState, type Layer } from "./types";

const RAD = Math.PI / 180;

/** Points along the great circle from a to b (unit vectors), at most `stepDeg` apart. */
export function arc(a: Vec3, b: Vec3, stepDeg = 3): Vec3[] {
  const dot = Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1] + a[2] * b[2]));
  const ang = Math.acos(dot);
  const n = Math.max(1, Math.ceil(ang / (stepDeg * RAD)));
  if (ang < 1e-9) return [a, b];
  const s = Math.sin(ang);
  const out: Vec3[] = [];
  for (let i = 0; i <= n; i++) {
    const u = i / n;
    const ka = Math.sin((1 - u) * ang) / s;
    const kb = Math.sin(u * ang) / s;
    out.push([a[0] * ka + b[0] * kb, a[1] * ka + b[1] * kb, a[2] * ka + b[2] * kb]);
  }
  return out;
}

/** Running arc length (degrees) along unit-vector points. */
function arcLengths(pts: readonly Vec3[]): number[] {
  const out = [0];
  for (let i = 1; i < pts.length; i++) {
    const a = pts[i - 1];
    const b = pts[i];
    const d = Math.max(-1, Math.min(1, a[0] * b[0] + a[1] * b[1] + a[2] * b[2]));
    out.push(out[i - 1] + Math.acos(d) / RAD);
  }
  return out;
}

const COLORS = {
  grid: [0.2, 0.26, 0.42],
  galEquator: [0.42, 0.52, 0.85],
  celEquator: [0.3, 0.55, 0.5],
  constellations: [0.38, 0.46, 0.72],
  rim: 0x7090ff,
} as const;

const MW_VERT = /* glsl */ `
varying vec3 vWorld;
void main() {
  vec4 w = modelMatrix * vec4(position, 1.0);
  vWorld = w.xyz;
  gl_Position = projectionMatrix * viewMatrix * w;
}
`;

const MW_FRAG = /* glsl */ `
uniform sampler2D uTex;
uniform float uOpacity;
varying vec3 vWorld;
void main() {
  vec3 p = normalize(vWorld);
  float u = fract(atan(-p.z, p.x) / 6.28318531);
  float v = 0.5 + asin(clamp(p.y, -1.0, 1.0)) / 3.14159265;
  float g = texture2D(uTex, vec2(u, v)).r;
  vec3 c = mix(vec3(0.24, 0.32, 0.62), vec3(1.0, 0.86, 0.68), smoothstep(0.45, 1.0, g));
  gl_FragColor = vec4(themed(c) * g * uOpacity * facing(vWorld), 1.0);
}
`;

export class GlobeLayer implements Layer {
  readonly object = new THREE.Group();
  private readonly band: THREE.ShaderMaterial;
  private readonly grid: LineMaterial;
  private readonly celestial: LineMaterial;
  private readonly constellations: LineMaterial;
  private readonly rim: FresnelMaterial;
  private readonly gridLines: THREE.LineSegments;
  private readonly celLines: THREE.LineSegments;
  private readonly conLines: THREE.LineSegments;
  private readonly bandMesh: THREE.Mesh;

  /** lines: constellation polylines as flat [l, b, …] arrays (constellations.json). */
  constructor(
    shared: SharedUniforms,
    lines: readonly (readonly number[])[],
    milkyWay: THREE.Texture,
  ) {
    // Milky Way band.
    this.band = lightMaterial(shared, {
      vertexShader: MW_VERT,
      fragmentShader: MW_FRAG,
      uniforms: { uTex: { value: milkyWay }, uOpacity: { value: 1 } },
    });
    this.bandMesh = new THREE.Mesh(new THREE.SphereGeometry(R_G, 128, 64), this.band);
    this.object.add(this.bandMesh);

    // Galactic grid: parallels every 30° (the equator brighter) and meridians.
    const g = new SegmentBuilder();
    for (const b of [-60, -30, 0, 30, 60]) {
      const pts: Vec3[] = [];
      for (let l = 0; l <= 360; l += 2) pts.push(dir(l, b));
      g.polyline(
        pts.map((p) => p.map((c) => c * R_G)),
        b === 0 ? COLORS.galEquator : COLORS.grid,
      );
    }
    for (let l = 0; l < 360; l += 30) {
      const pts: Vec3[] = [];
      for (let b = -80; b <= 80; b += 2) pts.push(dir(l, b));
      g.polyline(
        pts.map((p) => p.map((c) => c * R_G)),
        COLORS.grid,
      );
    }
    this.grid = lineMaterial(shared, 1, true);
    this.gridLines = new THREE.LineSegments(g.geometry(), this.grid);
    this.object.add(this.gridLines);

    // Celestial equator, dashed.
    const c = new SegmentBuilder();
    const eq: Vec3[] = [];
    for (let ra = 0; ra <= 360; ra += 2) {
      const p = eqToGal(ra, 0);
      eq.push(dir(p.l, p.b));
    }
    c.polyline(
      eq.map((p) => p.map((x) => x * R_G)),
      COLORS.celEquator,
      arcLengths(eq),
    );
    this.celestial = lineMaterial(shared, 3, true);
    this.celLines = new THREE.LineSegments(c.geometry(), this.celestial);
    this.object.add(this.celLines);

    // Constellations: great-circle arcs between their stars.
    const k = new SegmentBuilder();
    for (const line of lines) {
      const pts: Vec3[] = [];
      for (let i = 0; i + 3 < line.length; i += 2) {
        const seg = arc(dir(line[i], line[i + 1]), dir(line[i + 2], line[i + 3]));
        pts.push(...(pts.length ? seg.slice(1) : seg));
      }
      k.polyline(
        pts.map((p) => p.map((x) => x * R_G * 0.999)),
        COLORS.constellations,
      );
    }
    this.constellations = lineMaterial(shared, 1, true);
    this.conLines = new THREE.LineSegments(k.geometry(), this.constellations);
    this.object.add(this.conLines);

    // The rim, seen from outside.
    this.rim = fresnelMaterial(shared, COLORS.rim, 2.6);
    this.object.add(new THREE.Mesh(new THREE.SphereGeometry(R_G * 1.002, 96, 48), this.rim));

    this.object.traverse((o) => (o.frustumCulled = false));
  }

  update(f: FrameState) {
    const fade = 1 - smoothstep(0, 0.8, f.t);
    this.object.visible = fade > 0.002;
    if (!this.object.visible) return;
    const camDist = Math.hypot(...f.camPos);
    const outside = smoothstep(R_G * 1.05, R_G * 1.8, camDist);
    // The band is calmer from inside, where the stars and lines need to read.
    this.band.uniforms.uOpacity.value = fade * (f.layers.milkyWay ? 0.55 + 0.3 * outside : 0);
    this.bandMesh.visible = f.layers.milkyWay;
    this.grid.uniforms.uOpacity.value = fade * 0.9;
    this.gridLines.visible = f.layers.grid;
    this.celestial.uniforms.uOpacity.value = fade * 0.9;
    this.celLines.visible = f.layers.celestial;
    this.constellations.uniforms.uOpacity.value = fade * 0.75;
    this.conLines.visible = f.layers.constellations;
    this.rim.uniforms.uOpacity.value = fade * outside * 0.55;
  }

  dispose() {
    disposeTree(this.object);
  }
}
