// ── Space dust ──────────────────────────────────────────────────────────────
// Between the targets there is nothing to see go by, so moving would feel like
// standing still. While the user moves, faint streaks of dust fill the space
// around the camera: a box of random motes that repeats forever, sized to the
// speed, each drawn as a line along its own motion. Purely decoration.

import * as THREE from "three";
import { lightMaterial, type SharedUniforms } from "../shaders";
import { clamp } from "../zoom";
import { rng } from "./disc";
import { disposeTree, type FrameState, type Layer } from "./types";

const MOTES = 420;
/** Seconds of motion a streak shows. */
const SHUTTER = 0.045;

const VERT = /* glsl */ `
attribute float aTail;
uniform vec3 uOffset;
uniform vec3 uFocus;
uniform vec3 uStreak;
uniform float uBox;
varying float vAlpha;
void main() {
  // Everything is relative to the camera: exact however far from the Sun.
  vec3 q = fract(position - uOffset) - 0.5;
  vec3 p = q * uBox + uFocus - aTail * uStreak;
  gl_Position = projectionMatrix * vec4(mat3(viewMatrix) * p, 1.0);
  // Fade out toward the box's sides, so motes don't pop in and out.
  vec3 e = smoothstep(0.5, 0.34, abs(q));
  vAlpha = e.x * e.y * e.z * (1.0 - 0.85 * aTail);
}
`;

const FRAG = /* glsl */ `
uniform float uOpacity;
varying float vAlpha;
void main() {
  gl_FragColor = vec4(themed(vec3(0.62, 0.72, 1.0)) * vAlpha * uOpacity, 1.0);
}
`;

const frac = (x: number) => x - Math.floor(x);

export class DustLayer implements Layer {
  readonly object = new THREE.Group();
  /** Two boxes, one twice the other, cross-faded as the speed changes. */
  private readonly boxes: { line: THREE.LineSegments; mat: THREE.ShaderMaterial }[] = [];

  constructor(shared: SharedUniforms) {
    const r = rng(7);
    const pos = new Float32Array(MOTES * 6);
    const tail = new Float32Array(MOTES * 2);
    for (let i = 0; i < MOTES; i++) {
      const p = [r(), r(), r()];
      pos.set(p, i * 6);
      pos.set(p, i * 6 + 3);
      tail[i * 2 + 1] = 1;
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute("position", new THREE.BufferAttribute(pos, 3));
    g.setAttribute("aTail", new THREE.BufferAttribute(tail, 1));
    for (let i = 0; i < 2; i++) {
      const mat = lightMaterial(shared, {
        vertexShader: VERT,
        fragmentShader: FRAG,
        uniforms: {
          uOffset: { value: new THREE.Vector3() },
          uFocus: { value: new THREE.Vector3() },
          uStreak: { value: new THREE.Vector3() },
          uBox: { value: 1 },
          uOpacity: { value: 0 },
        },
      });
      const line = new THREE.LineSegments(g, mat);
      line.frustumCulled = false;
      this.boxes.push({ line, mat });
      this.object.add(line);
    }
  }

  update(f: FrameState) {
    const speed = Math.hypot(...f.velocity);
    this.object.visible = f.t >= 1 && speed > f.half * 0.02;
    if (!this.object.visible) return;
    // Faster than about three view heights a second the motes would only
    // flicker, so the box grows with the speed instead.
    const size = Math.log2(6 * f.half * Math.max(1, speed / (3 * f.half)));
    const n = Math.floor(size);
    const strength = 0.8 * clamp(speed / (0.8 * f.half), 0, 1);
    this.boxes.forEach(({ mat }, i) => {
      const box = 2 ** (n + i);
      const u = mat.uniforms;
      u.uBox.value = box;
      u.uOffset.value.set(...f.focus.map((c) => frac(c / box)));
      u.uFocus.value.set(...f.focus.map((c, k) => c - f.camPos[k]));
      u.uStreak.value.set(...f.velocity.map((c) => c * SHUTTER));
      u.uOpacity.value = strength * (i === 0 ? 1 - (size - n) : size - n);
    });
  }

  dispose() {
    disposeTree(this.object);
  }
}
