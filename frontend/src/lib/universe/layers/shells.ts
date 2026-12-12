// ── Distance shells ─────────────────────────────────────────────────────────
// Bubbles around the Sun at 10, 30, 100, 300 … light years, each with a ring
// in the galactic plane and its celestial equator dashed. Each shows only
// while it is a sensible size on screen, so two or three are visible at once.

import * as THREE from "three";
import { dir, eqToGal } from "../coords";
import {
  SegmentBuilder,
  circleXZ,
  fresnelMaterial,
  lineMaterial,
  type FresnelMaterial,
  type LineMaterial,
  type SharedUniforms,
} from "../shaders";
import { smoothstep } from "../zoom";
import type { FrameState, Layer } from "./types";

export const SHELL_RADII: readonly number[] = (() => {
  const out: number[] = [];
  for (let e = 1; e <= 9; e++) {
    out.push(10 ** e);
    if (e < 9) out.push(3 * 10 ** e);
  }
  return out;
})();

/** How visible the shell of radius r is when the view's half-height is half. */
export function shellAlpha(r: number, half: number, t: number): number {
  const k = r / half;
  return smoothstep(0.08, 0.22, k) * (1 - smoothstep(0.75, 1.15, k)) * smoothstep(0.6, 1, t);
}

interface Shell {
  r: number;
  group: THREE.Group;
  bubble: FresnelMaterial;
  ring: LineMaterial;
  equator: LineMaterial;
}

export class ShellsLayer implements Layer {
  readonly object = new THREE.Group();
  private readonly shells: Shell[] = [];
  /** Shell opacities this frame, for their labels. */
  readonly alphas = new Map<number, number>();

  constructor(shared: SharedUniforms) {
    const sphere = new THREE.SphereGeometry(1, 64, 32);
    const ringGeo = (() => {
      const b = new SegmentBuilder();
      b.polyline(circleXZ(1, 180), [0.3, 0.42, 0.72]);
      return b.geometry();
    })();
    const eqGeo = (() => {
      const b = new SegmentBuilder();
      const pts: number[][] = [];
      const dist: number[] = [];
      for (let ra = 0; ra <= 360; ra += 2) {
        const p = eqToGal(ra, 0);
        pts.push([...dir(p.l, p.b)]);
        dist.push(ra);
      }
      b.polyline(pts, [0.24, 0.5, 0.45], dist);
      return b.geometry();
    })();

    for (const r of SHELL_RADII) {
      const group = new THREE.Group();
      group.scale.setScalar(r);
      const bubble = fresnelMaterial(shared, 0x5a78d0, 3.5);
      const ring = lineMaterial(shared);
      const equator = lineMaterial(shared, 4);
      group.add(new THREE.Mesh(sphere, bubble));
      group.add(new THREE.LineSegments(ringGeo, ring));
      group.add(new THREE.LineSegments(eqGeo, equator));
      group.traverse((o) => (o.frustumCulled = false));
      this.object.add(group);
      this.shells.push({ r, group, bubble, ring, equator });
    }
  }

  update(f: FrameState) {
    this.alphas.clear();
    for (const s of this.shells) {
      const a = f.layers.grid ? shellAlpha(s.r, f.half, f.t) : 0;
      s.group.visible = a > 0.003;
      if (!s.group.visible) continue;
      this.alphas.set(s.r, a);
      s.bubble.uniforms.uOpacity.value = a * 0.35;
      s.ring.uniforms.uOpacity.value = a * 0.8;
      s.equator.uniforms.uOpacity.value = f.layers.celestial ? a * 0.6 : 0;
    }
  }

  dispose() {
    // Geometries are shared by every shell: dispose each once.
    const seen = new Set<unknown>();
    this.object.traverse((o) => {
      const m = o as THREE.Mesh;
      if (m.geometry && !seen.has(m.geometry)) {
        seen.add(m.geometry);
        m.geometry.dispose();
      }
    });
    for (const s of this.shells) {
      s.bubble.dispose();
      s.ring.dispose();
      s.equator.dispose();
    }
  }
}
