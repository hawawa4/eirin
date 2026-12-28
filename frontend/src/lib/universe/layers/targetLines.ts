// ── Lines to the targets ────────────────────────────────────────────────────
// Arrows: one segment from the Sun to each target, dark at the Sun and the
// target's colour at its end. Drop lines: from each target in the Milky Way
// down to the galactic plane, with a small circle at its foot, so heights
// above or below the disc read at a glance.

import * as THREE from "three";
import { lineMaterial, type LineMaterial, type SharedUniforms } from "../shaders";
import { band, smoothstep } from "../zoom";
import type { FrameState, Layer } from "./types";

/** What the line layers need of a target each frame. */
export interface TargetPoint {
  pos: readonly number[];
  rgb: readonly number[];
  /** 0…1: how visible the target is (unknown distances fade as the view unfolds). */
  alpha: number;
  dist: number;
}

const FOOT_SEGS = 20;
/** Targets farther than this from the Sun get no drop line (not in the Milky Way). */
const DROP_MAX_DIST = 150_000;

function dynamicGeometry(vertices: number): THREE.BufferGeometry {
  const g = new THREE.BufferGeometry();
  const pos = new THREE.BufferAttribute(new Float32Array(vertices * 3), 3);
  const col = new THREE.BufferAttribute(new Float32Array(vertices * 3), 3);
  pos.setUsage(THREE.DynamicDrawUsage);
  col.setUsage(THREE.DynamicDrawUsage);
  g.setAttribute("position", pos);
  g.setAttribute("aColor", col);
  g.setAttribute("aDash", new THREE.BufferAttribute(new Float32Array(vertices).fill(-1), 1));
  return g;
}

export class TargetLinesLayer implements Layer {
  readonly object = new THREE.Group();
  private arrows: THREE.LineSegments | null = null;
  private drops: THREE.LineSegments | null = null;
  private readonly arrowMat: LineMaterial;
  private readonly dropMat: LineMaterial;
  private count = -1;

  constructor(shared: SharedUniforms) {
    this.arrowMat = lineMaterial(shared);
    this.dropMat = lineMaterial(shared);
  }

  private ensure(n: number) {
    if (n === this.count) return;
    this.count = n;
    for (const l of [this.arrows, this.drops]) {
      if (l) {
        this.object.remove(l);
        l.geometry.dispose();
      }
    }
    this.arrows = new THREE.LineSegments(dynamicGeometry(Math.max(1, n * 2)), this.arrowMat);
    this.drops = new THREE.LineSegments(
      dynamicGeometry(Math.max(1, n * (2 + FOOT_SEGS * 2))),
      this.dropMat,
    );
    for (const l of [this.arrows, this.drops]) {
      l.frustumCulled = false;
      this.object.add(l);
    }
  }

  update(f: FrameState, targets: readonly TargetPoint[] = []) {
    this.ensure(targets.length);
    const arrows = this.arrows!;
    const drops = this.drops!;

    const arrowO = f.layers.arrows ? smoothstep(0.35, 0.95, f.z) : 0;
    arrows.visible = arrowO > 0.003 && targets.length > 0;
    this.arrowMat.uniforms.uOpacity.value = arrowO * 0.55;
    if (arrows.visible) {
      const pos = arrows.geometry.getAttribute("position") as THREE.BufferAttribute;
      const col = arrows.geometry.getAttribute("aColor") as THREE.BufferAttribute;
      targets.forEach((t, i) => {
        pos.setXYZ(i * 2, 0, 0, 0);
        pos.setXYZ(i * 2 + 1, t.pos[0], t.pos[1], t.pos[2]);
        col.setXYZ(i * 2, 0, 0, 0);
        col.setXYZ(i * 2 + 1, t.rgb[0] * t.alpha, t.rgb[1] * t.alpha, t.rgb[2] * t.alpha);
      });
      pos.needsUpdate = true;
      col.needsUpdate = true;
    }

    const dropO = f.layers.grid ? f.t * band(f.half, 600, 2_500, 150_000, 600_000) : 0;
    drops.visible = dropO > 0.003 && targets.length > 0;
    this.dropMat.uniforms.uOpacity.value = dropO * 0.6;
    if (drops.visible) {
      const pos = drops.geometry.getAttribute("position") as THREE.BufferAttribute;
      const col = drops.geometry.getAttribute("aColor") as THREE.BufferAttribute;
      const rFoot = 0.012 * f.half;
      const per = 2 + FOOT_SEGS * 2;
      targets.forEach((t, i) => {
        const base = i * per;
        const on = t.dist > 0 && t.dist < DROP_MAX_DIST ? t.alpha : 0;
        const [x, y, z] = t.pos;
        const c = t.rgb.map((v) => v * on * 0.8);
        pos.setXYZ(base, x, y, z);
        pos.setXYZ(base + 1, x, 0, z);
        col.setXYZ(base, c[0], c[1], c[2]);
        col.setXYZ(base + 1, c[0] * 0.5, c[1] * 0.5, c[2] * 0.5);
        for (let k = 0; k < FOOT_SEGS; k++) {
          const a0 = (k / FOOT_SEGS) * Math.PI * 2;
          const a1 = ((k + 1) / FOOT_SEGS) * Math.PI * 2;
          pos.setXYZ(base + 2 + k * 2, x + rFoot * Math.cos(a0), 0, z + rFoot * Math.sin(a0));
          pos.setXYZ(base + 3 + k * 2, x + rFoot * Math.cos(a1), 0, z + rFoot * Math.sin(a1));
          col.setXYZ(base + 2 + k * 2, c[0] * 0.5, c[1] * 0.5, c[2] * 0.5);
          col.setXYZ(base + 3 + k * 2, c[0] * 0.5, c[1] * 0.5, c[2] * 0.5);
        }
      });
      pos.needsUpdate = true;
      col.needsUpdate = true;
    }
  }

  dispose() {
    this.arrows?.geometry.dispose();
    this.drops?.geometry.dispose();
    this.arrowMat.dispose();
    this.dropMat.dispose();
  }
}
