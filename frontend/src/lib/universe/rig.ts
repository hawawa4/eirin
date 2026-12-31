// ── The camera rig ──────────────────────────────────────────────────────────
// Where the camera is and how it moves. It always looks at a focus point from
// some distance (the zoom); what differs is who decides where that point is:
//
//   home    the view's own centre (autoFocus): the Sun, then the Milky Way,
//           then the Local Group. How the view starts, and where the stops go.
//   free    wherever the user left it: moving, panning and zooming at the
//           pointer all take the camera off home, and nothing pulls it back.
//   target  a target the camera flew to and orbits.
//
// Pure (no three.js), so all of it is unit-tested. The renderer calls step()
// every frame and draws what it finds here.

import { GC, LOCAL_GROUP, R_G, SUN, add, dist3, lerp3, scale, type Vec3 } from "./coords";
import {
  NO_STEER,
  Thruster,
  anglesOf,
  axes,
  easeInOut,
  flightSeconds,
  orbitDir,
  zoomPath,
  type Axes,
  type Steer,
  type ZoomPath,
} from "./flight";
import {
  HOME_HALF,
  MIN_TRUE_HALF,
  STOPS,
  Z_MAX,
  Z_MIN,
  autoFocus,
  clamp,
  easeFactor,
  freeState,
  nearestStop,
  viewHalfHeight,
  zForHalfHeight,
  zMinFree,
  zoomState,
  type StopName,
  type ZoomState,
} from "./zoom";

const RAD = Math.PI / 180;
const PITCH_MAX = 89.5 * RAD;
/** How far above the galactic plane the Universe stop looks from. */
const UNIVERSE_TILT = 50 * RAD;
/** The view doesn't leave the farthest reaches the targets are in, light years. */
const EDGE = 3e9;
/** Taking off from the sky or the globe goes here first: just past true scale. */
const Z_TAKEOFF = 2.15;
/** A flight home ends a little early, so the fold into the globe follows on smoothly. */
const HOME_CUT = 0.93;

/** What the view shows, saved and restored between visits. */
export interface ViewState {
  z: number;
  yaw: number;
  pitch: number;
  /** Where the user left the camera's focus point; null = the view's own centre. */
  at: Vec3 | null;
}

/** What the rig needs to know about the targets. */
export interface Places {
  /** A target's position when unfolded by t; null when it has no known distance. */
  locate: (key: string, t: number) => Vec3 | null;
  /** Distance from a point to the nearest target (or the Sun), light years. */
  clearance: (p: Vec3) => number;
}

/** Where a zoom holds the view: a point on screen, from the centre in half view heights. */
export interface ScreenPoint {
  x: number;
  y: number;
}

interface Flight {
  /** Follows a target… */
  key: string | null;
  /** …or goes to a point. */
  to: Vec3;
  from: Vec3;
  path: ZoomPath;
  s: number;
  seconds: number;
  /** Ends early, at this fraction. */
  cut: number;
  land: () => void;
}

/** a + 2πk closest to ref. */
function nearAngle(a: number, ref: number): number {
  return a + Math.round((ref - a) / (2 * Math.PI)) * 2 * Math.PI;
}

export class CameraRig {
  // Current values ease toward goals.
  private z = STOPS.sky;
  private gz = STOPS.sky;
  private yaw = Math.PI / 2;
  private gyaw = Math.PI / 2;
  private pitch = 0;
  private gpitch = 0;
  private at: Vec3 = SUN;
  private mode: "home" | "free" | "target" = "home";
  private key: string | null = null;
  /** 0 at home … 1 away, eased, for what is drawn differently out there. */
  private out = 0;

  private flight: Flight | null = null;
  /** Waits for the targets to unfold, then flies there. */
  private afterTakeoff: (() => void) | null = null;
  /** A world point the zoom under way keeps still on screen. */
  private anchor: Vec3 | null = null;

  private steer: Steer = NO_STEER;
  /** Arrow keys: turning right / up, each −1 … 1. */
  private turning = { x: 0, y: 0 };
  private readonly thruster = new Thruster();
  private vel: Vec3 = [0, 0, 0];

  constructor(
    private readonly places: Places,
    private readonly reducedMotion = false,
  ) {}

  // ── What the renderer draws ───────────────────────────────────────────────

  get zoom(): ZoomState {
    return this.stateAt(this.z);
  }
  /** The zoom number, never below true scale's 2 once the camera is off home. */
  get level(): number {
    return this.mode === "home" ? this.z : Math.max(2, this.z);
  }
  get focus(): Vec3 {
    return this.at;
  }
  /** Camera direction from the focus point. */
  get offset(): Vec3 {
    return orbitDir(this.yaw, this.pitch);
  }
  get axes(): Axes {
    return axes(this.yaw, this.pitch);
  }
  get heading(): number {
    return this.yaw;
  }
  get focusKey(): string | null {
    return this.key;
  }
  /** The camera is off home: nothing pulls it back. */
  get away(): boolean {
    return this.mode !== "home";
  }
  /** How far the change from home to away has got, 0 … 1. */
  get adrift(): number {
    return this.out;
  }
  /** Light years a second, while the user moves. */
  get velocity(): Vec3 {
    return this.vel;
  }
  /** No warp effects: the user is not moving, or asked for reduced motion. */
  get still(): boolean {
    return this.reducedMotion || !this.vel.some((c) => c !== 0);
  }
  get stop(): StopName | null {
    return this.mode === "home" && !this.flight ? nearestStop(this.z) : null;
  }

  private stateAt(z: number): ZoomState {
    return this.mode === "home" ? zoomState(z) : freeState(z);
  }

  private inside(z: number): boolean {
    return this.mode === "home" && zoomState(z).D < R_G * 0.9;
  }

  // ── Saved view ────────────────────────────────────────────────────────────

  getView(): ViewState {
    const at = this.mode === "home" ? null : this.at;
    return { z: this.gz, yaw: this.gyaw, pitch: this.gpitch, at };
  }

  /** Restores a saved view at once (no easing). */
  setView(v: ViewState) {
    this.halt();
    this.key = null;
    this.mode = v.at ? "free" : "home";
    this.out = v.at ? 1 : 0;
    this.at = v.at ?? SUN;
    this.z = this.gz = clamp(v.z, this.zMin(), Z_MAX);
    this.yaw = this.gyaw = v.yaw;
    this.pitch = this.gpitch = clamp(v.pitch, -PITCH_MAX, PITCH_MAX);
    if (!v.at) this.at = autoFocus(viewHalfHeight(this.zoom));
  }

  // ── Turning and zooming ───────────────────────────────────────────────────

  private zMin(): number {
    return this.mode === "home" ? Z_MIN : zMinFree(dist3(this.at, SUN));
  }

  /** Turns the view by angles (radians), as the arrow keys do. */
  turn(dyaw: number, dpitch: number) {
    const sign = this.inside(this.z) ? 1 : -1;
    this.gyaw += dyaw * sign;
    this.gpitch = clamp(this.gpitch - dpitch * sign, -PITCH_MAX, PITCH_MAX);
  }

  /** Drag by shares of the view's height: inside the sky it grabs the sky, outside it orbits. */
  drag(dx: number, dy: number) {
    const k = this.inside(this.z) ? this.zoom.fov * RAD : -1.2 * Math.PI;
    this.gyaw += dx * k;
    this.gpitch = clamp(this.gpitch - dy * k, -PITCH_MAX, PITCH_MAX);
    // Direct manipulation: no easing lag behind the pointer.
    this.yaw = this.gyaw;
    this.pitch = this.gpitch;
  }

  /**
   * Zooms by dz, keeping what is at a point on screen in place (`near`: a
   * target there, whose depth is then used). While the view is still centred
   * on the Sun it only zooms: that is the way between sky, globe and universe.
   */
  zoomBy(dz: number, screen?: ScreenPoint, near?: Vec3) {
    this.cancelFlight();
    this.anchor = null;
    if (screen && this.mode !== "target") {
      const half = viewHalfHeight(this.zoom);
      if (this.mode === "home" && dz < 0 && this.z >= 2 && half > HOME_HALF) this.leaveHome();
      if (this.mode === "free") {
        const { right, up } = this.axes;
        const under = add(this.at, add(scale(right, screen.x * half), scale(up, screen.y * half)));
        this.anchor = dz < 0 && near ? near : under;
      }
    }
    this.gz = clamp(this.gz + dz, this.zMin(), Z_MAX);
  }

  /** Zooms so the view shows `half` light years around its centre (true scale). */
  zoomToHalf(half: number) {
    this.cancelFlight();
    this.anchor = null;
    this.gz = zForHalfHeight(half, this.mode === "home" ? 2 : this.zMin());
  }

  // ── Moving ────────────────────────────────────────────────────────────────

  /** What the user is holding: the camera moves until it is let go. */
  setSteer(s: Steer) {
    this.steer = s;
    if (s.x || s.y || s.z) {
      this.cancelFlight();
      this.anchor = null;
      if (this.mode === "home" && this.gz < 2) this.gz = Z_TAKEOFF;
    }
  }

  setTurning(x: number, y: number) {
    this.turning = { x, y };
  }

  /** Slides the view sideways by shares of its height, as if grabbing it. */
  pan(dx: number, dy: number) {
    if (this.zoom.t < 1) {
      this.drag(dx, dy);
      return;
    }
    this.cancelFlight();
    this.anchor = null;
    this.leaveHome();
    const w = 2 * viewHalfHeight(this.zoom);
    const { right, up } = this.axes;
    this.moveTo(add(this.at, add(scale(right, -dx * w), scale(up, dy * w))));
  }

  private leaveHome() {
    this.mode = "free";
    this.key = null;
  }

  private moveTo(p: Vec3) {
    const r = Math.hypot(...p);
    this.at = r > EDGE ? scale(p, EDGE / r) : p;
  }

  /** Lets go of a target: the camera stays where it is. */
  release() {
    this.cancelFlight();
    if (this.mode === "target") this.leaveHome();
  }

  // ── Travelling ────────────────────────────────────────────────────────────

  goToStop(stop: StopName) {
    this.halt();
    const to = STOPS[stop];
    // The Milky Way reads best from above its plane, not edge-on.
    const tilt = () => {
      if (stop === "universe" && Math.abs(this.gpitch) < UNIVERSE_TILT * 0.7)
        this.gpitch = UNIVERSE_TILT;
    };
    if (this.mode !== "home") {
      tilt();
      const land = () => {
        this.mode = "home";
        this.key = null;
      };
      if (stop === "universe") {
        this.fly(null, GC, viewHalfHeight(zoomState(to)), land);
      } else {
        const fold = () => {
          land();
          this.goToStop(stop);
        };
        this.fly(null, SUN, MIN_TRUE_HALF * 1.05, fold, HOME_CUT);
      }
      return;
    }
    // Stepping out of the sky (or back in) swings the camera round, so the
    // side of the globe you were looking at stays in front of you.
    if (this.inside(this.gz) !== this.inside(to)) {
      this.gyaw += Math.PI;
      this.gpitch = -this.gpitch;
    }
    tilt();
    this.gz = to;
  }

  /**
   * Brings a target into view: on the globe the view turns to face it (unless
   * `unfold`), at true scale the camera flies there and orbits it.
   */
  goToTarget(key: string, unfold = false) {
    const there = this.places.locate(key, 1);
    if (!there || (!unfold && this.stateAt(this.gz).t < 0.5)) {
      const p = this.places.locate(key, 0);
      if (p) this.face(p);
      return;
    }
    const d = Math.hypot(...there);
    // Close enough to leave the crowd around the Sun behind.
    const half = clamp(d * 0.03, Math.min(MIN_TRUE_HALF, d * 0.4), 400_000);
    this.atTrueScale(() => {
      this.fly(key, there, half, () => {
        this.mode = "target";
        this.key = key;
      });
    });
  }

  /** Flies to a point in space, to a view of `half` light years (default: as now). */
  goToPoint(p: Vec3, half?: number) {
    this.atTrueScale(() => {
      this.fly(null, p, half ?? viewHalfHeight(this.zoom), () => this.leaveHome());
    });
  }

  /** Zooms into a merged group (its label was clicked). */
  goToGroup(kind: "mw" | "lg") {
    if (kind === "mw") this.goToPoint(GC, 60_000);
    else this.goToPoint(LOCAL_GROUP, 2.5e6);
  }

  /** Turns to face a point on the globe. */
  private face(p: Vec3) {
    const a = anglesOf(this.inside(this.gz) ? scale(p, -1) : p);
    this.gyaw = nearAngle(a.yaw, this.yaw);
    this.gpitch = clamp(a.pitch, -PITCH_MAX, PITCH_MAX);
  }

  /** Runs a flight now, or once the targets have unfolded. */
  private atTrueScale(then: () => void) {
    this.halt();
    if (this.zoom.t >= 1) {
      then();
      return;
    }
    this.gz = Z_TAKEOFF;
    this.afterTakeoff = then;
  }

  private fly(key: string | null, to: Vec3, half: number, land: () => void, cut = 1) {
    // From here the camera is off home: true scale all the way.
    this.leaveHome();
    const from = this.at;
    const path = zoomPath(dist3(from, to), 2 * viewHalfHeight(this.zoom), 2 * half);
    this.flight = { key, to, from, path, s: 0, seconds: flightSeconds(path.length), cut, land };
    if (this.reducedMotion) this.advance(Infinity);
  }

  private cancelFlight() {
    if (this.flight) this.gz = this.z;
    this.flight = null;
    this.afterTakeoff = null;
  }

  /** Stops everything under way: a flight, a zoom's anchor, gliding. */
  private halt() {
    this.cancelFlight();
    this.anchor = null;
    this.thruster.stop();
    this.vel = [0, 0, 0];
  }

  // ── Frame ─────────────────────────────────────────────────────────────────

  private advance(dt: number) {
    const fl = this.flight!;
    fl.s = Math.min(1, fl.s + dt / fl.seconds);
    const e = easeInOut(fl.s);
    const done = e >= fl.cut;
    const p = fl.path.at(done && fl.cut === 1 ? 1 : e);
    const to = (fl.key && this.places.locate(fl.key, 1)) || fl.to;
    this.at = lerp3(fl.from, to, p.along);
    this.z = this.gz = 2 + Math.log10(p.width / 2 / MIN_TRUE_HALF);
    if (done) {
      this.flight = null;
      fl.land();
    }
  }

  /** Moves on by dt seconds. True while there is more to come. */
  step(dt: number): boolean {
    const before = [this.z, this.yaw, this.pitch, this.out, ...this.at];
    const k = easeFactor(dt);
    this.out = settle(this.out, this.away ? 1 : 0, easeFactor(dt, 2.5), 0.005);

    if (this.turning.x || this.turning.y) {
      // As fast as the view is wide, so a narrow field doesn't fly past.
      const rate = this.zoom.fov * RAD * dt;
      this.turn(-this.turning.x * rate, this.turning.y * rate);
    }
    this.yaw = settle(this.yaw, this.gyaw, k, 1e-5);
    this.pitch = settle(this.pitch, this.gpitch, k, 1e-5);

    if (this.flight) {
      this.advance(dt);
      return true;
    }

    const half0 = viewHalfHeight(this.zoom);
    this.z = settle(this.z, this.gz, k, 1e-4);
    if (this.afterTakeoff && this.zoom.t >= 1) {
      const go = this.afterTakeoff;
      this.afterTakeoff = null;
      go();
      return true;
    }
    if (this.anchor) {
      const f = viewHalfHeight(this.zoom) / half0;
      this.moveTo(add(this.anchor, scale(add(this.at, scale(this.anchor, -1)), f)));
      if (this.z === this.gz) this.anchor = null;
    }
    this.fly3(dt);
    this.recentre(k);

    const after = [this.z, this.yaw, this.pitch, this.out, ...this.at];
    const held = !!(this.steer.x || this.steer.y || this.steer.z);
    return held || this.thruster.moving || after.some((v, i) => v !== before[i]);
  }

  /** Moves the way the user steers, once the targets are where they belong. */
  private fly3(dt: number) {
    const { x, y, z } = this.steer;
    const held = !!(x || y || z);
    if ((!held && !this.thruster.moving) || this.zoom.t < 1) {
      this.vel = [0, 0, 0];
      return;
    }
    if (held && this.mode !== "free") this.leaveHome();
    const half = viewHalfHeight(this.zoom);
    this.vel = this.thruster.step(dt, this.steer, this.axes, half, this.places.clearance(this.at));
    this.moveTo(add(this.at, scale(this.vel, dt)));
    // Far from the Sun the closest view is wider (see zMinFree).
    this.gz = Math.max(this.gz, this.zMin());
  }

  /** At home and around a target, the focus point eases to where it belongs. */
  private recentre(k: number) {
    if (this.mode === "free") return;
    const half = viewHalfHeight(this.zoom);
    const goal =
      this.mode === "target" && this.key ? this.places.locate(this.key, 1) : autoFocus(half);
    if (!goal) {
      this.leaveHome();
      return;
    }
    this.at = dist3(goal, this.at) < Math.max(half * 1e-4, 1e-3) ? goal : lerp3(this.at, goal, k);
  }
}

/** Eases a toward its goal, landing on it once within eps. */
function settle(a: number, goal: number, k: number, eps: number): number {
  const v = a + (goal - a) * k;
  return Math.abs(goal - v) < eps ? goal : v;
}
