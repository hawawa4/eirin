import type * as THREE from "three";
import type { Vec3 } from "../coords";

/** What the user can switch on and off (the Layers menu). */
export interface LayerToggles {
  photos: boolean;
  arrows: boolean;
  labels: boolean;
  milkyWay: boolean;
  constellations: boolean;
  /** Galactic grid, distance shells and galactic rings. */
  grid: boolean;
  /** Celestial equator and pole. */
  celestial: boolean;
}

export const DEFAULT_LAYERS: LayerToggles = {
  photos: true,
  arrows: true,
  labels: true,
  milkyWay: true,
  constellations: true,
  grid: true,
  celestial: true,
};

/** The view as it is this frame, handed to every layer. */
export interface FrameState {
  z: number;
  /** Unfold fraction, 0 (globe) … 1 (true scale). */
  t: number;
  /** Camera distance from the focus point. */
  D: number;
  /** Half the view's height at the focus point, light years. */
  half: number;
  fov: number;
  camPos: Vec3;
  focus: Vec3;
  /** Light years a second, while the user moves (else zero). */
  velocity: Vec3;
  /** 0 while the view keeps its own centre … 1 once the user has flown off. */
  adrift: number;
  camera: THREE.PerspectiveCamera;
  layers: LayerToggles;
}

export interface Layer {
  readonly object: THREE.Object3D;
  update(f: FrameState): void;
  dispose(): void;
}

/** Disposes every geometry and material under obj. */
export function disposeTree(obj: THREE.Object3D) {
  obj.traverse((o) => {
    const m = o as THREE.Mesh;
    m.geometry?.dispose();
    const mat = m.material as THREE.Material | THREE.Material[] | undefined;
    if (Array.isArray(mat)) mat.forEach((x) => x.dispose());
    else mat?.dispose();
  });
}
