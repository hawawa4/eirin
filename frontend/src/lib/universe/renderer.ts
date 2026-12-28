// ── The Universe view's engine ──────────────────────────────────────────────
// three.js scene, camera and render loop, the layers, the unfolding of the
// targets, and the HTML overlay on top. Loaded on demand (dynamic import) so
// only the Universe tab pays for three.js. Renders only while something
// moves: a frame is requested on input and kept going until the view settles.

import * as THREE from "three";
import type * as app from "$models/app";
import type { Theme } from "../types";
import constellations from "./data/constellations.json";
import sky from "./data/sky.json";
import milkyWayUrl from "./data/milkyway.png";
import { GC, LOCAL_GROUP, R_G, SUN, add, dir, lerp3, scale, formatLy, type Vec3 } from "./coords";
import {
  MIN_TRUE_HALF,
  STOPS,
  Z_MAX,
  Z_MIN,
  autoFocus,
  band,
  clamp,
  easeFactor,
  nearestStop,
  smoothstep,
  unfoldRadius,
  viewHalfHeight,
  zForHalfHeight,
  zoomState,
  type StopName,
} from "./zoom";
import { sharedUniforms, type SharedUniforms } from "./shaders";
import { StarsLayer } from "./layers/stars";
import { GlobeLayer } from "./layers/globe";
import { DiscLayer, buildGalaxy, type Cloud } from "./layers/disc";
import { ShellsLayer } from "./layers/shells";
import { StructureLayer } from "./layers/structure";
import { TargetLinesLayer, type TargetPoint } from "./layers/targetLines";
import { DEFAULT_LAYERS, type FrameState, type Layer, type LayerToggles } from "./layers/types";
import { Overlay, type GroupLabel, type ScreenTarget, type Tag } from "./overlay";
import { categoryRgb } from "./palette";
import type { Rect } from "./sizing";

const RAD = Math.PI / 180;
const PITCH_MAX = 89.5 * RAD;
/** A merged group's label replaces its members once it is this small on screen (px radius). */
const MERGE_PX = 28;
/** Targets within this distance of the Galactic Center belong to the Milky Way. */
const MW_RADIUS = 80_000;
/** Targets within this distance of the Sun belong to the Local Group. */
const LG_RADIUS = 5e6;

/** How far above the galactic plane the Universe stop looks from (radians). */
const UNIVERSE_TILT = 50 * RAD;

const BG: Record<Theme, number> = { blue: 0x03040a, red: 0x060101, grey: 0x050506 };

/** What the view shows, saved and restored between visits. */
export interface ViewState {
  z: number;
  yaw: number;
  pitch: number;
}

/** What the UI around the canvas needs to know, each frame it changes. */
export interface ViewInfo {
  z: number;
  t: number;
  half: number;
  stop: StopName | null;
  focusKey: string | null;
  /** Focus point, for the minimap (light years). */
  focus: Vec3;
  /** Camera yaw (radians), for the minimap's view arrow. */
  yaw: number;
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

interface Flight {
  key: string;
  start: number;
  dur: number;
  fromFocus: Vec3;
  fromZ: number;
  toZ: number;
  hop: number;
}

function easeInOut(s: number): number {
  return s < 0.5 ? 4 * s * s * s : 1 - Math.pow(-2 * s + 2, 3) / 2;
}

/** The camera's offset direction from its focus point for a yaw/pitch. */
function orbitDir(yaw: number, pitch: number): Vec3 {
  return [Math.cos(pitch) * Math.sin(yaw), Math.sin(pitch), Math.cos(pitch) * Math.cos(yaw)];
}

/** yaw/pitch whose orbit direction is v. */
function anglesOf(v: Vec3): { yaw: number; pitch: number } {
  const r = Math.hypot(...v) || 1;
  return { yaw: Math.atan2(v[0], v[2]), pitch: Math.asin(clamp(v[1] / r, -1, 1)) };
}

/** a + 2πk closest to ref. */
function nearAngle(a: number, ref: number): number {
  return a + Math.round((ref - a) / (2 * Math.PI)) * 2 * Math.PI;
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
  private readonly reducedMotion =
    window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;

  // The view: current values ease toward goals.
  private z = STOPS.sky;
  private yaw = Math.PI / 2;
  private pitch = 0;
  private gz = STOPS.sky;
  private gyaw = Math.PI / 2;
  private gpitch = 0;
  private focus: Vec3 = SUN;
  private focusKey: string | null = null;
  private flight: Flight | null = null;
  private moving = true;
  private lastInfo = "";

  constructor(
    canvas: HTMLCanvasElement,
    overlayRoot: HTMLElement,
    private readonly cb: RendererCallbacks,
  ) {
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
    for (const l of [disc, this.structure, this.shells, globe, this.lines]) {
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
    if (this.focusKey && !targets.some((t) => t.key === this.focusKey)) this.focusKey = null;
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
    return { z: this.gz, yaw: this.gyaw, pitch: this.gpitch };
  }

  /** Restores a saved view at once (no easing). */
  setView(v: ViewState) {
    this.z = this.gz = clamp(v.z, Z_MIN, Z_MAX);
    this.yaw = this.gyaw = v.yaw;
    this.pitch = this.gpitch = clamp(v.pitch, -PITCH_MAX, PITCH_MAX);
    this.focus = autoFocus(viewHalfHeight(zoomState(this.z)));
    this.request();
  }

  // ── Navigation ────────────────────────────────────────────────────────────

  private inside(z: number): boolean {
    return zoomState(z).D < R_G * 0.9;
  }

  goToStop(stop: StopName) {
    const to = STOPS[stop];
    this.flight = null;
    if (stop !== "universe") this.focusKey = null;
    // Stepping out of the sky (or back in) swings the camera round, so the
    // side of the globe you were looking at stays in front of you.
    if (this.inside(this.gz) !== this.inside(to)) {
      this.gyaw += Math.PI;
      this.gpitch = -this.gpitch;
    }
    // The Milky Way reads best from above its plane, not edge-on.
    if (stop === "universe" && Math.abs(this.gpitch) < UNIVERSE_TILT * 0.7) {
      this.gpitch = UNIVERSE_TILT;
    }
    this.gz = to;
    this.request();
  }

  zoomBy(dz: number) {
    this.flight = null;
    this.gz = clamp(this.gz + dz, Z_MIN, Z_MAX);
    if (this.focusKey && this.gz < 1.6) this.focusKey = null;
    this.request();
  }

  /** Zooms so the view shows `half` light years around the focus (true scale). */
  zoomToHalf(half: number) {
    this.flight = null;
    this.gz = zForHalfHeight(half);
    this.request();
  }

  /** Turns the view by angles (radians), as the arrow keys do. */
  turn(dyaw: number, dpitch: number) {
    const sign = this.inside(this.z) ? 1 : -1;
    this.gyaw += dyaw * sign;
    this.gpitch = clamp(this.gpitch - dpitch * sign, -PITCH_MAX, PITCH_MAX);
    this.request();
  }

  /** Drag by screen pixels: inside the sky it grabs the sky, outside it orbits. */
  drag(dx: number, dy: number) {
    if (this.h < 1) return;
    if (this.inside(this.z)) {
      const k = (zoomState(this.z).fov * RAD) / this.h;
      this.gyaw += dx * k;
      this.gpitch = clamp(this.gpitch - dy * k, -PITCH_MAX, PITCH_MAX);
    } else {
      const k = (1.2 * Math.PI) / this.h;
      this.gyaw -= dx * k;
      this.gpitch = clamp(this.gpitch + dy * k, -PITCH_MAX, PITCH_MAX);
    }
    // Direct manipulation: no easing lag behind the pointer.
    this.yaw = this.gyaw;
    this.pitch = this.gpitch;
    this.request();
  }

  /**
   * Brings a target into view: on the globe the view turns to face it; at
   * true scale the camera flies there and orbits it.
   */
  focusTarget(key: string) {
    const tg = this.targets.find((x) => x.t.key === key);
    if (!tg) return;
    const t = zoomState(this.gz).t;
    if (t < 0.5 || !(tg.t.distanceLy > 0)) {
      const o: Vec3 = this.inside(this.gz) ? scale(tg.dir, -1) : tg.dir;
      const a = anglesOf(o);
      this.gyaw = nearAngle(a.yaw, this.yaw);
      this.gpitch = clamp(a.pitch, -PITCH_MAX, PITCH_MAX);
      this.request();
      return;
    }
    const toZ = zForHalfHeight(clamp(tg.t.distanceLy * 0.03, MIN_TRUE_HALF, 400_000));
    const to = this.positionOf(tg, 1);
    const gap = Math.hypot(to[0] - this.focus[0], to[1] - this.focus[1], to[2] - this.focus[2]);
    const peak = zForHalfHeight(gap * 0.6);
    const hop = Math.max(0, peak - Math.max(this.z, toZ));
    if (this.reducedMotion) {
      this.focusKey = key;
      this.focus = to;
      this.z = this.gz = toZ;
      this.flight = null;
      this.request();
      return;
    }
    this.flight = {
      key,
      start: performance.now(),
      dur: 1300 + 350 * hop,
      fromFocus: this.focus,
      fromZ: this.z,
      toZ,
      hop,
    };
    this.request();
  }

  /** Stops orbiting a target: the view drifts back to its natural centre. */
  unfocus() {
    this.flight = null;
    this.focusKey = null;
    this.request();
  }

  /** Zooms into a merged group (its label was clicked). */
  openGroup(kind: "mw" | "lg") {
    this.unfocus();
    this.gz = zForHalfHeight(kind === "mw" ? 60_000 : 2.5e6);
    this.request();
  }

  get focused(): string | null {
    return this.focusKey;
  }

  // ── Frame ─────────────────────────────────────────────────────────────────

  request() {
    if (!this.active || this.raf) return;
    this.raf = requestAnimationFrame((now) => this.frame(now));
  }

  private positionOf(tg: Target3, t: number): Vec3 {
    return scale(tg.dir, unfoldRadius(R_G, tg.t.distanceLy, t));
  }

  private step(now: number) {
    const dt = this.lastTime ? Math.min(0.1, (now - this.lastTime) / 1000) : 1 / 60;
    this.lastTime = now;
    const k = easeFactor(dt);
    const before = [this.z, this.yaw, this.pitch, ...this.focus];

    if (this.flight) {
      const fl = this.flight;
      const s = clamp((now - fl.start) / fl.dur, 0, 1);
      const e = easeInOut(s);
      this.z = this.gz = fl.fromZ + (fl.toZ - fl.fromZ) * e + fl.hop * Math.sin(Math.PI * s);
      const tg = this.targets.find((x) => x.t.key === fl.key);
      const to = tg ? this.positionOf(tg, zoomState(this.z).t) : fl.fromFocus;
      this.focus = lerp3(fl.fromFocus, to, e);
      this.yaw += (this.gyaw - this.yaw) * k;
      this.pitch += (this.gpitch - this.pitch) * k;
      if (s >= 1) {
        this.flight = null;
        this.focusKey = fl.key;
      }
      this.moving = true;
      return;
    }

    this.z += (this.gz - this.z) * k;
    this.yaw += (this.gyaw - this.yaw) * k;
    this.pitch += (this.gpitch - this.pitch) * k;
    if (Math.abs(this.gz - this.z) < 1e-4) this.z = this.gz;
    if (Math.abs(this.gyaw - this.yaw) < 1e-5) this.yaw = this.gyaw;
    if (Math.abs(this.gpitch - this.pitch) < 1e-5) this.pitch = this.gpitch;

    const half = viewHalfHeight(zoomState(this.z));
    const tg = this.focusKey ? this.targets.find((x) => x.t.key === this.focusKey) : undefined;
    const goal = tg ? this.positionOf(tg, zoomState(this.z).t) : autoFocus(half);
    const gap = Math.hypot(
      goal[0] - this.focus[0],
      goal[1] - this.focus[1],
      goal[2] - this.focus[2],
    );
    this.focus = gap < half * 1e-4 ? goal : lerp3(this.focus, goal, k);

    const after = [this.z, this.yaw, this.pitch, ...this.focus];
    this.moving = after.some((v, i) => v !== before[i]);
  }

  private frame(now: number) {
    this.raf = 0;
    if (!this.active || this.w < 1) return;
    const wasMoving = this.moving;
    this.step(now);

    const zs = zoomState(this.z);
    const half = viewHalfHeight(zs);
    const o = orbitDir(this.yaw, this.pitch);
    const camPos = add(this.focus, scale(o, zs.D));
    const cam = this.camera;
    cam.position.set(camPos[0], camPos[1], camPos[2]);
    cam.up.set(0, 1, 0);
    const look = zs.D > 0 ? this.focus : add(this.focus, scale(o, -1));
    cam.lookAt(look[0], look[1], look[2]);
    cam.fov = zs.fov;
    cam.aspect = this.w / this.h;
    const span = Math.max(zs.D, R_G);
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
    this.shared.uPxPerUnit.value = (this.h * dpr) / (2 * Math.tan((zs.fov * RAD) / 2));

    const f: FrameState = {
      z: this.z,
      t: zs.t,
      D: zs.D,
      half,
      fov: zs.fov,
      camPos,
      focus: this.focus,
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
      z: this.z,
      t: zs.t,
      half,
      stop: nearestStop(this.z),
      focusKey: this.focusKey,
      focus: this.focus,
      yaw: this.yaw,
    };
    const sig = `${info.z.toFixed(4)}|${info.focusKey}|${info.focus.map((v) => v.toFixed(0)).join()}|${info.yaw.toFixed(3)}`;
    if (sig !== this.lastInfo) {
      this.lastInfo = sig;
      this.cb.oninfo(info);
    }

    if (this.moving || this.flight) this.request();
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
    front: boolean;
  } {
    const cam = this.camera;
    const v = this.v.set(p[0], p[1], p[2]).applyMatrix4(cam.matrixWorldInverse);
    const cx = v.x;
    const cy = v.y;
    const front = v.z < -cam.near;
    v.applyMatrix4(cam.projectionMatrix);
    return { x: ((v.x + 1) / 2) * this.w, y: ((1 - v.y) / 2) * this.h, cx, cy, front };
  }

  /** Pixels per light year at a world point's depth. */
  private pxPerLy(p: readonly number[]): number {
    const cam = this.camera;
    const depth = -this.v.set(p[0], p[1], p[2]).applyMatrix4(cam.matrixWorldInverse).z;
    if (depth <= 0) return Infinity;
    return this.h / 2 / (Math.tan((cam.fov * RAD) / 2) * depth);
  }

  private onScreen(p: { x: number; y: number; front: boolean }, margin = 30): boolean {
    return (
      p.front && p.x > -margin && p.x < this.w + margin && p.y > -margin && p.y < this.h + margin
    );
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
        x: s.x,
        y: s.y,
        onScreen: this.onScreen(s),
        camX: s.cx,
        camY: s.cy,
        alpha: p.alpha,
        facing,
        merged,
      };
    });

    const groups: GroupLabel[] = [];
    if (mwCount > 0) {
      const s = this.project(GC);
      groups.push({ kind: "mw", x: s.x, y: s.y, onScreen: this.onScreen(s, 0), count: mwCount });
    }
    if (lgCount > 0) {
      const s = this.project(LOCAL_GROUP);
      groups.push({ kind: "lg", x: s.x, y: s.y, onScreen: this.onScreen(s, 0), count: lgCount });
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
