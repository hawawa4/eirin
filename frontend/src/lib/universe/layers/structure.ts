// ── Milky Way structure ─────────────────────────────────────────────────────
// Guides for reading positions at Milky Way scale: a thin slab showing the
// disc's thickness (is a target in the disc or above it?), rings around the
// Galactic Center with the Sun's orbit dashed, and the direction of the north
// celestial pole from the Sun.

import * as THREE from "three";
import { GC, GC_DIST, dir, eqToGal } from "../coords";
import {
  SegmentBuilder,
  circleXZ,
  lightMaterial,
  lineMaterial,
  type LineMaterial,
  type SharedUniforms,
} from "../shaders";
import { band } from "../zoom";
import { disposeTree, type FrameState, type Layer } from "./types";

/** The disc's radius and half-thickness, light years. */
const SLAB_R = 50_000;
const SLAB_H = 1_000;

const FLAT_VERT = /* glsl */ `
void main() {
  gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
}
`;

const FLAT_FRAG = /* glsl */ `
uniform vec3 uColor;
uniform float uOpacity;
void main() {
  gl_FragColor = vec4(themed(uColor) * uOpacity, 1.0);
}
`;

export class StructureLayer implements Layer {
  readonly object = new THREE.Group();
  private readonly slab = new THREE.Group();
  private readonly slabFill: THREE.ShaderMaterial;
  private readonly slabEdge: LineMaterial;
  private readonly rings: LineMaterial;
  private readonly ringLines: THREE.LineSegments;
  private readonly pole: THREE.LineSegments;
  private readonly poleMat: LineMaterial;

  constructor(shared: SharedUniforms) {
    // Slab: two faint discs and the rim between them.
    this.slabFill = lightMaterial(shared, {
      vertexShader: FLAT_VERT,
      fragmentShader: FLAT_FRAG,
      uniforms: { uColor: { value: new THREE.Color(0.28, 0.4, 0.78) }, uOpacity: { value: 0 } },
    });
    const disc = new THREE.CircleGeometry(SLAB_R, 128);
    disc.rotateX(-Math.PI / 2);
    for (const y of [-SLAB_H, SLAB_H]) {
      const m = new THREE.Mesh(disc, this.slabFill);
      m.position.set(GC[0], y, GC[2]);
      this.slab.add(m);
    }
    const edge = new SegmentBuilder();
    for (const y of [-SLAB_H, SLAB_H])
      edge.polyline(circleXZ(SLAB_R, 256, [GC[0], y, GC[2]]), [0.3, 0.45, 0.85]);
    for (let i = 0; i < 64; i++) {
      const a = (i / 64) * Math.PI * 2;
      const x = GC[0] + SLAB_R * Math.cos(a);
      const z = GC[2] + SLAB_R * Math.sin(a);
      edge.polyline(
        [
          [x, -SLAB_H, z],
          [x, SLAB_H, z],
        ],
        [0.3, 0.45, 0.85],
      );
    }
    this.slabEdge = lineMaterial(shared);
    this.slab.add(new THREE.LineSegments(edge.geometry(), this.slabEdge));
    this.object.add(this.slab);

    // Rings around the Galactic Center every 10 kly, and the Sun's orbit dashed.
    const rings = new SegmentBuilder();
    for (let r = 10_000; r <= 50_000; r += 10_000) {
      rings.polyline(circleXZ(r, 256, GC), [0.26, 0.36, 0.62]);
    }
    const orbit = circleXZ(GC_DIST, 360, GC);
    rings.polyline(
      orbit,
      [0.55, 0.62, 0.9],
      orbit.map((_, i) => (i / 360) * 2 * Math.PI * GC_DIST),
    );
    this.rings = lineMaterial(shared, 1600);
    this.ringLines = new THREE.LineSegments(rings.geometry(), this.rings);
    this.object.add(this.ringLines);

    // North celestial pole: a dashed line from the Sun, scaled to the view.
    const ncp = eqToGal(0, 90);
    const p = new SegmentBuilder();
    p.polyline([[0, 0, 0], [...dir(ncp.l, ncp.b)]], [0.4, 0.7, 0.62], [0, 1]);
    this.poleMat = lineMaterial(shared, 0.04);
    this.pole = new THREE.LineSegments(p.geometry(), this.poleMat);
    this.object.add(this.pole);

    this.object.traverse((o) => (o.frustumCulled = false));
  }

  update(f: FrameState) {
    // The slab helps while the disc's points are still sparse.
    const slab = f.layers.grid ? f.t * band(f.half, 150, 700, 9_000, 35_000) : 0;
    this.slab.visible = slab > 0.003;
    this.slabFill.uniforms.uOpacity.value = slab * 0.035;
    this.slabEdge.uniforms.uOpacity.value = slab * 0.25;

    const rings = f.layers.grid ? f.t * band(f.half, 3_000, 12_000, 300_000, 1_500_000) : 0;
    this.ringLines.visible = rings > 0.003;
    this.rings.uniforms.uOpacity.value = rings * 0.7;

    const pole = f.layers.celestial ? f.t * band(f.half, 500, 1_500, 1e8, 1e9) : 0;
    this.pole.visible = pole > 0.003;
    this.pole.scale.setScalar(0.5 * f.half);
    this.poleMat.uniforms.uOpacity.value = pole * 0.8;
  }

  /** Where the pole line ends, for its label. */
  poleTip(): THREE.Vector3 {
    const ncp = eqToGal(0, 90);
    return new THREE.Vector3(...dir(ncp.l, ncp.b)).multiplyScalar(this.pole.scale.x);
  }

  get poleVisible(): boolean {
    return this.pole.visible;
  }

  dispose() {
    disposeTree(this.object);
  }
}
