// ── The Universe view's engine ──────────────────────────────────────────────
// three.js scene and render loop, the layers, the unfolding of the targets, and
// the HTML overlay on top. Where the camera is and how it moves is the rig's
// business (rig.ts). Loaded on demand (dynamic import) so
// only the Universe tab pays for three.js. Renders only while something
// moves: a frame is requested on input and kept going until the view settles.

import * as THREE from "three";
import type * as app from "$models/app";
import type { Theme } from "../types";
import constellations from "./data/constellations.json";
import sky from "./data/sky.json";
import milkyWayUrl from "./data/milkyway.png";
import { GC, LOCAL_GROUP, R_G, SUN, add, dir, dist3, scale, formatLy, type Vec3 } from "./coords";
import { CameraRig, type ViewState } from "./rig";
import type { Steer } from "./flight";
import { band, smoothstep, unfoldRadius, viewHalfHeight, type StopName } from "./zoom";
import { sharedUniforms, type SharedUniforms } from "./shaders";
import { StarsLayer } from "./layers/stars";
import { GlobeLayer } from "./layers/globe";
import { DiscLayer, buildGalaxy, type Cloud } from "./layers/disc";
import { DustLayer } from "./layers/dust";
import { ShellsLayer } from "./layers/shells";
import { StructureLayer } from "./layers/structure";
import { TargetLinesLayer, type TargetPoint } from "./layers/targetLines";
import { DEFAULT_LAYERS, type FrameState, type Layer, type LayerToggles } from "./layers/types";
import { Overlay, type GroupLabel, type Placed, type ScreenTarget, type Tag } from "./overlay";
import { categoryRgb } from "./palette";
import type { Rect } from "./sizing";

const RAD = Math.PI / 180;
/** A merged group's label replaces its members once it is this small on screen (px radius). */
const MERGE_PX = 28;
/** Targets within this distance of the Galactic Center belong to the Milky Way. */
const MW_RADIUS = 80_000;
/** Targets within this distance of the Sun belong to the Local Group. */
const LG_RADIUS = 5e6;

/** A zoom in goes to the target within this many pixels of the pointer. */
const SNAP_PX = 45;
/** At full warp the field of view opens up by this many degrees. */
const WARP_FOV = 9;

const BG: Record<Theme, number> = { blue: 0x03040a, red: 0x060101, grey: 0x050506 };

/** What the UI around the canvas needs to know, each frame it changes. */
export interface ViewInfo {
  z: number;
  t: number;
  half: number;
  stop: StopName | null;
  focusKey: string | null;
  /** Focus point (light years). */
  focus: Vec3;
  /** Camera yaw (radians), for the minimap's arrow. */
  yaw: number;
  /** The user took the camera off the view's own centre. */
  away: boolean;
  /** Light years a second while the user moves, else 0. */
  speed: number;
}

export interface RendererCallbacks {
  onhover: (key: string | null) => void;
  oninfo: (info: ViewInfo) => void;
  /** The view stopped moving (save it). */
  onsettled: (v: ViewState) => void;
}

interface Target3 {
  t: app.UniverseTarget;
  dir: Vec3;
  rgb: [number, number, number];
}

export class UniverseRenderer {
  private readonly renderer: THREE.WebGLRenderer;
  private readonly scene = new THREE.Scene();
  private readonly skyScene = new THREE.Scene();
  private readonly camera = new THREE.PerspectiveCamera(70, 1, 1, 1e10);
  private readonly skyCamera = new THREE.PerspectiveCamera(70, 1, 0.1, 10);
  private readonly shared: SharedUniforms;
  private readonly texture: THREE.Texture;
  private readonly layers: Layer[] = [];
  private readonly stars: StarsLayer;
  private readonly shells: ShellsLayer;
  private readonly structure: StructureLayer;
  private readonly lines: TargetLinesLayer;
  private readonly overlay: Overlay;
  readonly galaxy: Cloud;

  private targets: Target3[] = [];
  private toggles: LayerToggles = { ...DEFAULT_LAYERS };
  private w = 0;
  private h = 0;
  private active = false;
  private raf = 0;
  private lastTime = 0;
  private reserved: Rect[] = [];
  private insets = { top: 0, right: 0, bottom: 0, left: 0 };
  private readonly rig: CameraRig;
  private moving = true;
  private lastInfo = "";

  constructor(
    canvas: HTMLCanvasElement,
    overlayRoot: HTMLElement,
    private readonly cb: RendererCallbacks,
  ) {
    this.rig = new CameraRig(
      {
        locate: (key, t) => {
          const tg = this.targets.find((x) => x.t.key === key);
          return tg && (t < 1 || tg.t.distanceLy > 0) ? this.positionOf(tg, t) : null;
        },
        clearance: (p) =>
          this.targets.reduce(
            (d, tg) => (tg.t.distanceLy > 0 ? Math.min(d, dist3(p, this.positionOf(tg, 1))) : d),
            dist3(p, SUN),
          ),
      },
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false,
    );
    this.renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: false });
    this.renderer.autoClear = false;
    this.shared = sharedUniforms(R_G);

    this.texture = new THREE.TextureLoader().load(milkyWayUrl, () => this.request());
    this.texture.colorSpace = THREE.NoColorSpace;
    this.texture.wrapS = THREE.RepeatWrapping;
    this.texture.generateMipmaps = false;
    this.texture.minFilter = THREE.LinearFilter;
    this.texture.magFilter = THREE.LinearFilter;

    this.stars = new StarsLayer(this.shared, sky.stars);
    this.skyScene.add(this.stars.object);

    const globe = new GlobeLayer(this.shared, constellations.lines, this.texture);
    const disc = new DiscLayer(this.shared);
    this.shells = new ShellsLayer(this.shared);
    this.structure = new StructureLayer(this.shared);
    this.lines = new TargetLinesLayer(this.shared);
    const dust = new DustLayer(this.shared);
    for (const l of [disc, this.structure, this.shells, globe, this.lines, dust]) {
      this.layers.push(l);
      this.scene.add(l.object);
    }
    this.galaxy = buildGalaxy();

    this.overlay = new Overlay(overlayRoot, { onhover: (k) => cb.onhover(k) });
    this.setTheme("blue");
  }

  // ── Inputs from the UI ────────────────────────────────────────────────────

  setTargets(targets: readonly app.UniverseTarget[]) {
    this.targets = targets.map((t) => ({ t, dir: dir(t.l, t.b), rgb: categoryRgb(t.category) }));
    this.overlay.setTargets(targets);
    this.request();
  }

  setLayers(l: LayerToggles) {
    this.toggles = { ...l };
    this.request();
  }

  setTheme(theme: Theme) {
    this.shared.uRed.value = theme === "red" ? 1 : 0;
    this.renderer.setClearColor(BG[theme]);
    this.overlay.theme = theme;
    this.request();
  }

  setHq(hq: boolean) {
    if (this.overlay.hq === hq) return;
    this.overlay.hq = hq;
    this.overlay.resetPhotos();
    this.request();
  }

  setSelected(key: string | null) {
    this.overlay.selected = key;
    this.request();
  }

  /** Screen areas the labels keep clear of, and how far edge chips stay from the edges. */
  setChrome(
    reserved: Rect[],
    insets: { top: number; right: number; bottom: number; left: number },
  ) {
    this.reserved = reserved;
    this.insets = insets;
    this.request();
  }

  setActive(on: boolean) {
    this.active = on;
    if (on) this.request();
    else if (this.raf) {
      cancelAnimationFrame(this.raf);
      this.raf = 0;
    }
  }

  resize(w: number, h: number, dpr: number) {
    if (w < 1 || h < 1) return; // hidden tab: keep the last size
    this.w = w;
    this.h = h;
    this.renderer.setPixelRatio(dpr);
    this.renderer.setSize(w, h, false);
    this.shared.uDpr.value = dpr;
    this.request();
  }

  getView(): ViewState {
    return this.rig.getView();
  }

  /** Restores a saved view at once (no easing). */
  setView(v: ViewState) {
    this.rig.setView(v);
    this.request();
  }

  // ── Navigation ────────────────────────────────────────────────────────────

  goToStop(stop: StopName) {
    this.rig.goToStop(stop);
    this.request();
  }

  /** Zooms, holding on to what is at a point of the canvas (pixels) if given. */
  zoomBy(dz: number, at?: { x: number; y: number }) {
    if (at && this.h > 0) {
      const k = 2 / this.h;
      const screen = { x: (at.x - this.w / 2) * k, y: (this.h / 2 - at.y) * k };
      this.rig.zoomBy(dz, screen, dz < 0 ? this.targetNear(at) : undefined);
    } else {
      this.rig.zoomBy(dz);
    }
    this.request();
  }

  /** The position of the target nearest a point of the canvas, if one is close to it. */
  private targetNear(at: { x: number; y: number }): Vec3 | undefined {
    let best: Vec3 | undefined;
    let bestPx = SNAP_PX;
    const D = this.rig.zoom.D;
    for (const tg of this.targets) {
      if (!(tg.t.distanceLy > 0)) continue;
      const p = this.positionOf(tg, this.rig.zoom.t);
      const s = this.project(p);
      // One much nearer or farther than the focus point would throw the view about.
      if (!s.front || s.depth < D / 4 || s.depth > D * 4) continue;
      const px = Math.hypot(s.x - at.x, s.y - at.y);
      if (px < bestPx) {
        bestPx = px;
        best = p;
      }
    }
    return best;
  }

  /** Zooms so the view shows `half` light years around the focus (true scale). */
  zoomToHalf(half: number) {
    this.rig.zoomToHalf(half);
    this.request();
  }

  /** Drag by screen pixels: inside the sky it grabs the sky, outside it orbits. */
  drag(dx: number, dy: number) {
    if (this.h < 1) return;
    this.rig.drag(dx / this.h, dy / this.h);
    this.request();
  }

  /** Slides the view by screen pixels. */
  pan(dx: number, dy: number) {
    if (this.h < 1) return;
    this.rig.pan(dx / this.h, dy / this.h);
    this.request();
  }

  /** What the user holds down: movement, and turning (right / up, −1 … 1). */
  setControls(steer: Steer, turn: { x: number; y: number }) {
    this.rig.setSteer(steer);
    this.rig.setTurning(turn.x, turn.y);
    this.request();
  }

  /**
   * Brings a target into view: on the globe the view turns to face it (unless
   * `unfold`); at true scale the camera flies there and orbits it.
   */
  focusTarget(key: string, unfold = false) {
    this.rig.goToTarget(key, unfold);
    this.request();
  }

  /** Flies to a point in space, at the current scale. */
  flyTo(p: Vec3) {
    this.rig.goToPoint(p);
    this.request();
  }

  /** Stops orbiting a target; the camera stays where it is. */
  unfocus() {
    this.rig.release();
    this.request();
  }

  /** Flies to a merged group (its label was clicked). */
  openGroup(kind: "mw" | "lg") {
    this.rig.goToGroup(kind);
    this.request();
  }

  get focused(): string | null {
    return this.rig.focusKey;
  }

  // ── Frame ─────────────────────────────────────────────────────────────────

  request() {
    if (!this.active || this.raf) return;
    this.raf = requestAnimationFrame((now) => this.frame(now));
  }

  private positionOf(tg: Target3, t: number): Vec3 {
    return scale(tg.dir, unfoldRadius(R_G, tg.t.distanceLy, t));
  }

  private frame(now: number) {
    this.raf = 0;
    if (!this.active || this.w < 1) return;
    const wasMoving = this.moving;
    const dt = this.lastTime ? Math.min(0.1, (now - this.lastTime) / 1000) : 1 / 60;
    this.lastTime = now;
    this.moving = this.rig.step(dt);

    const zs = this.rig.zoom;
    const half = viewHalfHeight(zs);
    const focus = this.rig.focus;
    const o = this.rig.offset;
    const camPos = add(focus, scale(o, zs.D));
    const velocity = this.rig.velocity;
    const speed = Math.hypot(...velocity);
    const cam = this.camera;
    cam.position.set(camPos[0], camPos[1], camPos[2]);
    cam.up.set(0, 1, 0);
    const look = zs.D > 0 ? focus : add(focus, scale(o, -1));
    cam.lookAt(look[0], look[1], look[2]);
    // Warp opens the view up a little, which is most of what makes it feel fast.
    cam.fov = zs.fov + (this.rig.still ? 0 : WARP_FOV * smoothstep(0, 5, Math.log(speed / half)));
    cam.aspect = this.w / this.h;
    const span = this.rig.away ? zs.D : Math.max(zs.D, R_G);
    cam.near = span * 0.002;
    cam.far = span * 1e7;
    cam.updateProjectionMatrix();
    cam.updateMatrixWorld();
    this.skyCamera.quaternion.copy(cam.quaternion);
    this.skyCamera.fov = cam.fov;
    this.skyCamera.aspect = cam.aspect;
    this.skyCamera.updateProjectionMatrix();

    this.shared.uCam.value.set(camPos[0], camPos[1], camPos[2]);
    const dpr = this.renderer.getPixelRatio();
    this.shared.uPxPerUnit.value = (this.h * dpr) / (2 * Math.tan((cam.fov * RAD) / 2));

    const f: FrameState = {
      z: this.rig.level,
      t: zs.t,
      D: zs.D,
      half,
      fov: cam.fov,
      camPos,
      focus,
      velocity,
      adrift: this.rig.adrift,
      camera: cam,
      layers: this.toggles,
    };

    // Targets where they are this frame.
    const unknownFade = 1 - smoothstep(0.3, 0.9, zs.t);
    const points: TargetPoint[] = this.targets.map((tg) => ({
      pos: this.positionOf(tg, zs.t),
      rgb: tg.rgb,
      alpha: tg.t.distanceLy > 0 ? 1 : unknownFade,
      dist: tg.t.distanceLy,
    }));

    this.stars.update(f);
    for (const l of this.layers) {
      if (l === this.lines) this.lines.update(f, points);
      else l.update(f);
    }

    this.renderer.clear();
    this.renderer.render(this.skyScene, this.skyCamera);
    this.renderer.render(this.scene, cam);

    this.renderOverlay(f, points);

    const info: ViewInfo = {
      z: this.rig.level,
      t: zs.t,
      half,
      stop: this.rig.stop,
      focusKey: this.rig.focusKey,
      focus,
      yaw: this.rig.heading,
      away: this.rig.away,
      speed,
    };
    const sig = `${half.toPrecision(5)}|${info.z.toFixed(4)}|${info.stop}|${info.away}|${speed.toPrecision(3)}|${info.focusKey}|${info.focus.map((v) => v.toFixed(0)).join()}|${info.yaw.toFixed(3)}`;
    if (sig !== this.lastInfo) {
      this.lastInfo = sig;
      this.cb.oninfo(info);
    }

    if (this.moving) this.request();
    else {
      this.lastTime = 0;
      if (wasMoving) this.cb.onsettled(this.getView());
    }
  }

  // ── Overlay ───────────────────────────────────────────────────────────────

  private readonly v = new THREE.Vector3();

  /** Camera-space position and screen position of a world point. */
  private project(p: readonly number[]): {
    x: number;
    y: number;
    cx: number;
    cy: number;
    depth: number;
    front: boolean;
  } {
    const cam = this.camera;
    const v = this.v.set(p[0], p[1], p[2]).applyMatrix4(cam.matrixWorldInverse);
    const cx = v.x;
    const cy = v.y;
    const depth = -v.z;
    const front = depth > cam.near;
    v.applyMatrix4(cam.projectionMatrix);
    return { x: ((v.x + 1) / 2) * this.w, y: ((1 - v.y) / 2) * this.h, cx, cy, depth, front };
  }

  /** Pixels per light year at a world point's distance, whichever way the camera looks. */
  private pxPerLy(p: Vec3): number {
    const d = dist3(p, this.camera.position.toArray());
    return this.h / 2 / (Math.tan((this.camera.fov * RAD) / 2) * Math.max(d, 1e-6));
  }

  private onScreen(p: { x: number; y: number; front: boolean }, margin = 30): boolean {
    return (
      p.front && p.x > -margin && p.x < this.w + margin && p.y > -margin && p.y < this.h + margin
    );
  }

  /** A projected point as the overlay wants it. */
  private place(s: ReturnType<UniverseRenderer["project"]>, margin: number): Placed {
    return { x: s.x, y: s.y, onScreen: this.onScreen(s, margin), camX: s.cx, camY: s.cy };
  }

  private renderOverlay(f: FrameState, points: TargetPoint[]) {
    const camDist = Math.hypot(...f.camPos);
    const toTrue = smoothstep(0, 0.3, f.t);

    // Fold the Milky Way, then the Local Group, into one label once tiny.
    const atTrue = f.t > 0.99;
    const lgSmall = atTrue && 3e6 * this.pxPerLy(LOCAL_GROUP) < MERGE_PX;
    const mwSmall = atTrue && 50_000 * this.pxPerLy(GC) < MERGE_PX;

    let mwCount = 0;
    let lgCount = 0;
    const screen: ScreenTarget[] = this.targets.map((tg, i) => {
      const p = points[i];
      const s = this.project(p.pos);
      // Far side of the globe, while the targets are still on it.
      let facing = 1;
      if (camDist > R_G) {
        const h =
          (tg.dir[0] * f.camPos[0] + tg.dir[1] * f.camPos[1] + tg.dir[2] * f.camPos[2]) / camDist -
          R_G / camDist;
        const fc = 0.26 + 0.74 * smoothstep(-0.015, 0.015, h);
        facing = 1 + (fc - 1) * smoothstep(R_G, R_G * 1.3, camDist);
      }
      facing = facing + (1 - facing) * toTrue;

      let merged: "mw" | "lg" | null = null;
      const d = p.dist;
      if (d > 0) {
        const fromGC = Math.hypot(p.pos[0] - GC[0], p.pos[1] - GC[1], p.pos[2] - GC[2]);
        if (lgSmall && d < LG_RADIUS) merged = "lg";
        else if (mwSmall && fromGC < MW_RADIUS) merged = "mw";
      }
      if (merged === "mw") mwCount++;
      if (merged === "lg") lgCount++;
      return {
        key: tg.t.key,
        ...this.place(s, 30),
        alpha: p.alpha,
        facing,
        merged,
      };
    });

    const groups: GroupLabel[] = [];
    if (mwCount > 0) {
      const s = this.project(GC);
      groups.push({ kind: "mw", ...this.place(s, 0), count: mwCount });
    }
    if (lgCount > 0) {
      const s = this.project(LOCAL_GROUP);
      groups.push({ kind: "lg", ...this.place(s, 0), count: lgCount });
    }

    const tags: Tag[] = [];
    // Distance shells: label on the side facing the viewer.
    const hx = f.camPos[0];
    const hz = f.camPos[2];
    const hl = Math.hypot(hx, hz) || 1;
    for (const [r, a] of this.shells.alphas) {
      const p = this.project([(hx / hl) * r, 0, (hz / hl) * r]);
      if (this.onScreen(p, 0))
        tags.push({ id: `shell${r}`, text: formatLy(r), x: p.x, y: p.y, alpha: a * 0.9 });
    }
    if (f.t > 0.5 && f.D > 0) {
      const s = this.project(SUN);
      if (this.onScreen(s, 0))
        tags.push({
          id: "sun",
          text: "Sun",
          x: s.x,
          y: s.y,
          alpha: smoothstep(0.5, 1, f.t) * (mwSmall ? 0 : 1),
        });
    }
    const gcA = f.t * band(f.half, 3_000, 9_000, 400_000, 2e6) * (mwSmall ? 0 : 1);
    if (gcA > 0.05) {
      const s = this.project(GC);
      if (this.onScreen(s, 0))
        tags.push({ id: "gc", text: "Galactic Center", x: s.x, y: s.y, alpha: gcA });
    }
    if (this.structure.poleVisible) {
      const s = this.project(this.structure.poleTip().toArray());
      if (this.onScreen(s, 0))
        tags.push({ id: "ncp", text: "North celestial pole", x: s.x, y: s.y, alpha: 0.7 });
    }

    this.overlay.render({
      t: f.t,
      w: this.w,
      h: this.h,
      targets: screen,
      groups,
      tags,
      reserved: this.reserved,
      insets: this.insets,
      photos: f.layers.photos,
      labels: f.layers.labels,
      chips: f.t > 0.98,
    });
  }

  dispose() {
    this.setActive(false);
    for (const l of this.layers) l.dispose();
    this.stars.dispose();
    this.texture.dispose();
    this.overlay.dispose();
    this.renderer.dispose();
  }
}
