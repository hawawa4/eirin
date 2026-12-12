// ── Background stars: the naked-eye sky at infinity ─────────────────────────
// Unit vectors drawn in their own scene by a camera that only turns, so they
// never move as the camera travels: a sky infinitely far away.

import * as THREE from "three";
import { dir } from "../coords";
import { POINT_SPRITE, lightMaterial, type SharedUniforms } from "../shaders";
import { smoothstep } from "../zoom";
import { disposeTree, type FrameState, type Layer } from "./types";

/** Star colour from its B−V index (blue-white hot stars to orange cool ones). */
export function bvColor(bv: number): [number, number, number] {
  const stops: [number, [number, number, number]][] = [
    [-0.3, [0.62, 0.72, 1.0]],
    [0.0, [0.8, 0.86, 1.0]],
    [0.4, [1.0, 0.98, 0.95]],
    [0.8, [1.0, 0.9, 0.74]],
    [1.2, [1.0, 0.78, 0.55]],
    [2.0, [1.0, 0.62, 0.42]],
  ];
  if (bv <= stops[0][0]) return stops[0][1];
  for (let i = 1; i < stops.length; i++) {
    const [b1, c1] = stops[i];
    const [b0, c0] = stops[i - 1];
    if (bv <= b1) {
      const u = (bv - b0) / (b1 - b0);
      return [0, 1, 2].map((k) => c0[k] + (c1[k] - c0[k]) * u) as [number, number, number];
    }
  }
  return stops[stops.length - 1][1];
}

const VERT = /* glsl */ `
attribute float aMag;
attribute vec3 aColor;
uniform float uZoom;
uniform float uDim;
varying vec3 vColor;
varying float vAlpha;
void main() {
  gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
  float size = clamp(7.0 - 0.85 * aMag, 2.0, 7.5) * uZoom;
  gl_PointSize = size * uDpr;
  vAlpha = clamp(1.5 - 0.17 * aMag, 0.35, 1.0) * uDim;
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

export class StarsLayer implements Layer {
  readonly object: THREE.Points;
  private readonly mat: THREE.ShaderMaterial;

  /** stars: flat [l, b, mag, bv, …] (sky.json). */
  constructor(shared: SharedUniforms, stars: readonly number[]) {
    const n = stars.length / 4;
    const pos = new Float32Array(n * 3);
    const mag = new Float32Array(n);
    const col = new Float32Array(n * 3);
    for (let i = 0; i < n; i++) {
      const [l, b, m, bv] = stars.slice(i * 4, i * 4 + 4);
      pos.set(dir(l, b), i * 3);
      mag[i] = m;
      col.set(bvColor(bv), i * 3);
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute("position", new THREE.BufferAttribute(pos, 3));
    g.setAttribute("aMag", new THREE.BufferAttribute(mag, 1));
    g.setAttribute("aColor", new THREE.BufferAttribute(col, 3));
    this.mat = lightMaterial(shared, {
      vertexShader: VERT,
      fragmentShader: FRAG,
      uniforms: { uZoom: { value: 1 }, uDim: { value: 1 } },
    });
    this.object = new THREE.Points(g, this.mat);
    this.object.frustumCulled = false;
  }

  update(f: FrameState) {
    // Zooming into the sky makes stars a little bigger, as in a planetarium.
    this.mat.uniforms.uZoom.value = Math.min(1.8, Math.sqrt(70 / f.fov));
    // Out at true scale they are only a backdrop.
    this.mat.uniforms.uDim.value = 1 - 0.6 * smoothstep(0.3, 1, f.t);
  }

  dispose() {
    disposeTree(this.object);
  }
}
