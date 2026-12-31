import { describe, expect, it } from "vitest";
import { CameraRig, type Places, type ScreenPoint } from "./rig";
import { NO_STEER } from "./flight";
import { GC, M31_POS, R_G, SUN, add, dir, dist3, scale, type Vec3 } from "./coords";
import { STOPS, unfoldRadius, viewHalfHeight } from "./zoom";

const NEBULA: Vec3 = scale(dir(209, -19), 1344);
const TARGETS: Record<string, Vec3> = { m42: NEBULA, m31: M31_POS };

const places: Places = {
  locate: (key, t) => {
    const p = TARGETS[key];
    if (!p) return null;
    const d = Math.hypot(...p);
    return scale(p, unfoldRadius(R_G, d, t) / d);
  },
  clearance: (p) => Math.min(...[SUN, NEBULA, M31_POS].map((q) => dist3(p, q))),
};

function make(stop?: "globe" | "universe") {
  const rig = new CameraRig(places);
  if (stop) rig.goToStop(stop);
  run(rig);
  return rig;
}

/** Runs until everything has settled, or for a time. */
function run(rig: CameraRig, seconds = 20): number {
  let n = 0;
  while (n < seconds * 60) {
    n++;
    if (!rig.step(1 / 60)) break;
  }
  return n / 60;
}

const half = (rig: CameraRig) => viewHalfHeight(rig.zoom);

/** Where a point lands on screen, from the centre in half view heights. */
function screenOf(rig: CameraRig, p: Vec3): ScreenPoint {
  const cam = add(rig.focus, scale(rig.offset, rig.zoom.D));
  const v = add(p, scale(cam, -1));
  const { right, up, forward } = rig.axes;
  const d = (a: Vec3) => a[0] * v[0] + a[1] * v[1] + a[2] * v[2];
  const k = Math.tan((rig.zoom.fov * Math.PI) / 360) * d(forward);
  return { x: d(right) / k, y: d(up) / k };
}

describe("home", () => {
  it("goes from the sky to the globe and out to the Milky Way", () => {
    const rig = make();
    expect(rig.stop).toBe("sky");
    rig.goToStop("globe");
    run(rig);
    expect(rig.stop).toBe("globe");
    rig.goToStop("universe");
    run(rig);
    expect(rig.stop).toBe("universe");
    expect(dist3(rig.focus, GC)).toBeLessThan(100);
    expect(rig.away).toBe(false);
  });

  it("zooms in and out between the globe and the universe with the pointer anywhere", () => {
    const rig = make("globe");
    rig.zoomBy(1.2, { x: 0.6, y: 0.4 });
    run(rig);
    expect(rig.zoom.t).toBe(1);
    rig.zoomBy(-1.2, { x: 0.6, y: 0.4 });
    run(rig);
    expect(rig.stop).toBe("globe");
    expect(rig.focus).toEqual(SUN);
  });
});

describe("moving", () => {
  it("goes where the camera looks and stays where it is left", () => {
    const rig = make("universe");
    const { forward } = rig.axes;
    const from = rig.focus;
    rig.setSteer({ ...NO_STEER, z: 1 });
    run(rig, 1);
    rig.setSteer(NO_STEER);
    run(rig);
    const gone = add(rig.focus, scale(from, -1));
    const d = Math.hypot(...gone);
    expect(d).toBeGreaterThan(half(rig) * 0.5);
    expect((gone[0] * forward[0] + gone[1] * forward[1] + gone[2] * forward[2]) / d).toBeCloseTo(1);
    expect(rig.away).toBe(true);

    // The point of it all: nothing pulls the camera back, whatever the zoom.
    const left = rig.focus;
    for (const dz of [1.5, 1, -2]) {
      rig.zoomBy(dz);
      run(rig);
      expect(rig.focus).toEqual(left);
    }
  });

  it("takes off from the globe: the targets unfold first", () => {
    const rig = make("globe");
    rig.setSteer({ ...NO_STEER, z: 1 });
    run(rig, 0.1);
    expect(rig.focus).toEqual(SUN);
    run(rig, 2);
    expect(rig.zoom.t).toBe(1);
    expect(rig.away).toBe(true);
    expect(dist3(rig.focus, SUN)).toBeGreaterThan(500);
  });

  it("reaches Andromeda from the Sun in a few seconds of warp, and slows down there", () => {
    const rig = make("globe");
    rig.goToPoint(SUN, 2_000);
    run(rig);
    // Look straight at it.
    const a = scale(M31_POS, -1 / Math.hypot(...M31_POS));
    const v = rig.getView();
    rig.setView({ ...v, yaw: Math.atan2(a[0], a[2]), pitch: Math.asin(a[1]) });
    rig.setSteer({ ...NO_STEER, z: 1, boost: true });
    let seconds = 0;
    while (seconds < 30 && dist3(rig.focus, M31_POS) > 10_000) {
      rig.step(1 / 60);
      seconds += 1 / 60;
    }
    expect(seconds).toBeGreaterThan(3);
    expect(seconds).toBeLessThan(16);
    expect(Math.hypot(...rig.velocity)).toBeLessThan(20_000);
  });

  it("lets go of a target when the user moves off", () => {
    const rig = make("universe");
    rig.goToTarget("m42");
    run(rig);
    expect(rig.focusKey).toBe("m42");
    rig.setSteer({ ...NO_STEER, x: 1 });
    run(rig, 0.5);
    expect(rig.focusKey).toBeNull();
  });
});

describe("panning and zooming at the pointer", () => {
  it("drags the point under the pointer along", () => {
    const rig = make("universe");
    const p = rig.focus;
    rig.pan(0.25, -0.1);
    const s = screenOf(rig, p);
    // Shares of the full height are twice as many half heights; screen y is down.
    expect(s.x).toBeCloseTo(0.5);
    expect(s.y).toBeCloseTo(0.2);
  });

  it("keeps the point under the pointer still, in and out", () => {
    const rig = make("universe");
    const at = { x: 0.7, y: -0.3 };
    const h = half(rig);
    const { right, up } = rig.axes;
    const p = add(rig.focus, add(scale(right, at.x * h), scale(up, at.y * h)));
    for (const dz of [-0.6, 1.1]) {
      rig.zoomBy(dz, at);
      run(rig, 0.1);
      expect(screenOf(rig, p).x).toBeCloseTo(at.x);
      run(rig);
      expect(screenOf(rig, p).x).toBeCloseTo(at.x);
      expect(screenOf(rig, p).y).toBeCloseTo(at.y);
    }
  });

  it("zooms in on a target near the pointer, at its own depth", () => {
    const rig = make("universe");
    const s = screenOf(rig, NEBULA);
    rig.zoomBy(-1.5, s, NEBULA);
    run(rig);
    expect(screenOf(rig, NEBULA).x).toBeCloseTo(s.x);
    expect(screenOf(rig, NEBULA).y).toBeCloseTo(s.y);
  });

  it("goes closer than the unfolding once away, without folding back", () => {
    const rig = make("universe");
    rig.goToTarget("m42");
    run(rig);
    rig.zoomBy(-10);
    run(rig);
    expect(rig.zoom.t).toBe(1);
    expect(half(rig)).toBeLessThan(50);
  });
});

describe("travelling", () => {
  it("flies to a target and orbits it", () => {
    const rig = make("universe");
    rig.goToTarget("m31");
    run(rig);
    expect(rig.focusKey).toBe("m31");
    expect(dist3(rig.focus, M31_POS)).toBeLessThan(1);
    rig.release();
    run(rig);
    expect(rig.focusKey).toBeNull();
    expect(dist3(rig.focus, M31_POS)).toBeLessThan(1);
  });

  it("only turns toward a target on the globe, unless asked to unfold", () => {
    const rig = make("globe");
    rig.goToTarget("m42");
    run(rig);
    expect(rig.stop).toBe("globe");
    expect(screenOf(rig, places.locate("m42", 0)!).x).toBeCloseTo(0, 2);
    rig.goToTarget("m42", true);
    run(rig);
    expect(rig.focusKey).toBe("m42");
  });

  it("comes home from anywhere", () => {
    for (const stop of ["sky", "globe", "universe"] as const) {
      const rig = make("universe");
      rig.goToTarget("m31");
      run(rig);
      rig.goToStop(stop);
      expect(run(rig)).toBeLessThan(6);
      expect(rig.stop).toBe(stop);
      expect(rig.away).toBe(false);
      expect(rig.focusKey).toBeNull();
      expect(rig.getView().z).toBeCloseTo(STOPS[stop]);
      expect(dist3(rig.focus, stop === "universe" ? GC : SUN)).toBeLessThan(100);
    }
  });

  it("can be interrupted, and stays there", () => {
    const rig = make("universe");
    rig.goToTarget("m31");
    run(rig, 1);
    rig.zoomBy(0.1);
    run(rig);
    const at = rig.focus;
    expect(rig.focusKey).toBeNull();
    expect(dist3(at, M31_POS)).toBeGreaterThan(1000);
    rig.zoomBy(0.5);
    run(rig);
    expect(rig.focus).toEqual(at);
  });

  it("jumps instead of flying with reduced motion", () => {
    const rig = new CameraRig(places, true);
    rig.goToTarget("m31", true);
    run(rig);
    expect(rig.focusKey).toBe("m31");
  });
});

describe("saved view", () => {
  it("comes back to where the user was", () => {
    const rig = make("universe");
    rig.pan(0.4, 0.2);
    rig.zoomBy(-3);
    run(rig);
    const again = new CameraRig(places);
    again.setView(rig.getView());
    run(again);
    expect(again.focus).toEqual(rig.focus);
    expect(half(again)).toBeCloseTo(half(rig));
    expect(again.away).toBe(true);
  });

  it("restores a view from before moving existed", () => {
    const rig = new CameraRig(places);
    rig.setView({ z: STOPS.universe, yaw: 1, pitch: 0.8, at: null });
    expect(rig.stop).toBe("universe");
    expect(dist3(rig.focus, GC)).toBeLessThan(100);
  });
});
