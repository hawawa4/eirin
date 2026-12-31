import { describe, expect, it } from "vitest";
import { NO_STEER, Thruster, anglesOf, axes, flightSeconds, orbitDir, zoomPath } from "./flight";
import type { Vec3 } from "./coords";

const dot = (a: Vec3, b: Vec3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];

describe("axes", () => {
  it("are perpendicular unit vectors looking at the focus", () => {
    for (const [yaw, pitch] of [
      [0, 0],
      [1.2, 0.7],
      [-2.5, -1.3],
    ]) {
      const a = axes(yaw, pitch);
      for (const v of [a.forward, a.right, a.up]) expect(dot(v, v)).toBeCloseTo(1);
      expect(dot(a.forward, a.right)).toBeCloseTo(0);
      expect(dot(a.forward, a.up)).toBeCloseTo(0);
      expect(dot(a.right, a.up)).toBeCloseTo(0);
      expect(dot(a.forward, orbitDir(yaw, pitch))).toBeCloseTo(-1);
    }
  });

  it("puts +X on the right when looking down −Z", () => {
    const a = axes(0, 0);
    expect(a.right[0]).toBeCloseTo(1);
    expect(a.up[1]).toBeCloseTo(1);
  });

  it("anglesOf undoes orbitDir", () => {
    const { yaw, pitch } = anglesOf(orbitDir(0.8, -0.4));
    expect(yaw).toBeCloseTo(0.8);
    expect(pitch).toBeCloseTo(-0.4);
  });
});

describe("zoomPath", () => {
  it("starts and ends where it should, at any scale", () => {
    for (const [d, w0, w1] of [
      [1e3, 4e3, 4e3],
      [2.5e6, 4e3, 1.5e5],
      [5e7, 3e5, 60],
      [10, 1e8, 1e3],
    ]) {
      const p = zoomPath(d, w0, w1);
      expect(p.at(0).along).toBeCloseTo(0);
      expect(p.at(0).width / w0).toBeCloseTo(1);
      expect(p.at(1).along).toBe(1);
      expect(p.at(1).width / w1).toBeCloseTo(1, 3);
    }
  });

  it("zooms out on the way when the place is far away", () => {
    const p = zoomPath(2.5e6, 4e3, 4e3);
    expect(p.at(0.5).width).toBeGreaterThan(1e6);
    expect(p.at(0.5).along).toBeCloseTo(0.5);
  });

  it("only moves forward, and has all but arrived before it zooms in close", () => {
    const p = zoomPath(5e7, 3e5, 4e3);
    let prev = 0;
    for (let s = 0; s <= 1; s += 0.02) {
      const { along, width } = p.at(s);
      expect(along).toBeGreaterThanOrEqual(prev);
      // What is left to cover always fits the view, give or take, near the end.
      if (s > 0.6) expect((1 - along) * 5e7).toBeLessThan(width * 2);
      prev = along;
    }
  });

  it("zooms in place when there is nowhere to go", () => {
    const p = zoomPath(0, 1e3, 1e5);
    expect(p.at(0.5).width).toBeCloseTo(1e4);
    expect(p.length).toBeGreaterThan(0);
  });

  it("takes longer for longer trips, within reason", () => {
    const near = flightSeconds(zoomPath(1e3, 4e3, 4e3).length);
    const far = flightSeconds(zoomPath(5e8, 4e3, 4e3).length);
    expect(far).toBeGreaterThan(near);
    expect(far).toBeLessThan(4);
  });
});

describe("Thruster", () => {
  const a = axes(0, 0);
  const run = (t: Thruster, steer: typeof NO_STEER, seconds: number, clearance = 1e9) => {
    let v: Vec3 = [0, 0, 0];
    for (let i = 0; i < seconds * 60; i++) v = t.step(1 / 60, steer, a, 1000, clearance);
    return Math.hypot(...v);
  };

  it("speeds up smoothly, then glides to a stop", () => {
    const t = new Thruster();
    const first = run(t, { ...NO_STEER, z: 1 }, 1 / 60);
    const full = run(t, { ...NO_STEER, z: 1 }, 1);
    expect(first).toBeLessThan(full * 0.2);
    expect(full).toBeCloseTo(1000, -1);
    expect(run(t, NO_STEER, 0.1)).toBeGreaterThan(0);
    expect(run(t, NO_STEER, 3)).toBe(0);
    expect(t.moving).toBe(false);
  });

  it("is no faster diagonally", () => {
    expect(run(new Thruster(), { ...NO_STEER, z: 1, x: 1 }, 2)).toBeCloseTo(1000, -1);
  });

  it("warps faster and faster, but slows down for a target", () => {
    const t = new Thruster();
    const boost = { ...NO_STEER, z: 1, boost: true };
    const early = run(t, boost, 1);
    const late = run(t, boost, 3);
    expect(late).toBeGreaterThan(early * 20);
    expect(run(t, boost, 0.1, 10_000)).toBeLessThan(13_000);
    // Never slower than plain warp, or it could not leave a target.
    expect(run(t, boost, 0.1, 0)).toBeCloseTo(3000, -2);
  });

  it("drops out of warp when boost is let go", () => {
    const t = new Thruster();
    run(t, { ...NO_STEER, z: 1, boost: true }, 5);
    expect(run(t, { ...NO_STEER, z: 1 }, 3)).toBeCloseTo(1000, -2);
  });
});
