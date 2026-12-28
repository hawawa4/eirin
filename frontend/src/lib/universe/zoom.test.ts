import { describe, expect, it } from "vitest";
import {
  D_GLOBE,
  MIN_TRUE_HALF,
  STOPS,
  Z_MAX,
  Z_MIN,
  autoFocus,
  band,
  nearestStop,
  unfoldRadius,
  viewHalfHeight,
  zForHalfHeight,
  zoomState,
} from "./zoom";
import { GC, LOCAL_GROUP } from "./coords";

describe("zoomState", () => {
  it("sits at the Sun inside the sky", () => {
    const s = zoomState(STOPS.sky);
    expect(s.D).toBe(0);
    expect(s.t).toBe(0);
    expect(s.fov).toBeLessThan(70);
  });

  it("is outside the globe, folded, at the Globe stop", () => {
    const s = zoomState(STOPS.globe);
    expect(s.D).toBeCloseTo(D_GLOBE);
    expect(s.t).toBe(0);
  });

  it("is at true scale with the Milky Way in view at the Universe stop", () => {
    const s = zoomState(STOPS.universe);
    expect(s.t).toBe(1);
    expect(viewHalfHeight(s)).toBeCloseTo(60_000, -2);
  });

  it("is continuous and monotonic in D", () => {
    let prev = zoomState(Z_MIN);
    for (let z = Z_MIN + 0.01; z <= Z_MAX; z += 0.01) {
      const s = zoomState(z);
      expect(s.D).toBeGreaterThanOrEqual(prev.D);
      expect(s.t).toBeGreaterThanOrEqual(prev.t);
      expect(Math.abs(s.fov - prev.fov)).toBeLessThan(1);
      // No jumps: D changes by at most a few percent per step past the globe.
      if (prev.D > 500) expect(s.D / prev.D).toBeLessThan(1.05);
      prev = s;
    }
  });

  it("clamps z", () => {
    expect(zoomState(-5)).toEqual(zoomState(Z_MIN));
    expect(zoomState(50)).toEqual(zoomState(Z_MAX));
  });
});

describe("zForHalfHeight", () => {
  it("inverts the true-scale range", () => {
    for (const half of [5_000, 60_000, 3e6, 1e8]) {
      expect(viewHalfHeight(zoomState(zForHalfHeight(half)))).toBeCloseTo(half, -1);
    }
  });

  it("never goes below true scale", () => {
    expect(zForHalfHeight(10)).toBe(2);
    expect(viewHalfHeight(zoomState(2))).toBeCloseTo(MIN_TRUE_HALF);
  });
});

describe("nearestStop", () => {
  it("names the closest stop", () => {
    expect(nearestStop(-1)).toBe("sky");
    expect(nearestStop(1.2)).toBe("globe");
    expect(nearestStop(STOPS.universe + 0.3)).toBe("universe");
  });
  it("names no stop between them", () => {
    expect(nearestStop(2)).toBeNull();
    expect(nearestStop(6)).toBeNull();
  });
});

describe("unfoldRadius", () => {
  it("goes from the globe to the true distance", () => {
    expect(unfoldRadius(1000, 2.5e6, 0)).toBeCloseTo(1000);
    expect(unfoldRadius(1000, 2.5e6, 1)).toBeCloseTo(2.5e6);
  });

  it("is linear in log-distance", () => {
    expect(unfoldRadius(1000, 1e6, 0.5)).toBeCloseTo(31_622.8, 0);
    expect(unfoldRadius(1000, 10, 0.5)).toBeCloseTo(100);
  });

  it("keeps unknown distances on the globe", () => {
    expect(unfoldRadius(1000, 0, 1)).toBe(1000);
  });
});

describe("autoFocus", () => {
  it("orbits the Sun up close", () => {
    expect(autoFocus(1000)).toEqual([0, 0, 0]);
  });

  it("orbits the Galactic Center when the Milky Way fills the view", () => {
    const f = autoFocus(200_000);
    f.forEach((c, i) => expect(c).toBeCloseTo(GC[i]));
  });

  it("orbits the Local Group from a few Mly across", () => {
    const f = autoFocus(5e6);
    f.forEach((c, i) => expect(c).toBeCloseTo(LOCAL_GROUP[i]));
  });
});

describe("band", () => {
  it("fades in, holds and fades out", () => {
    expect(band(1, 10, 100, 1e4, 1e5)).toBe(0);
    expect(band(1000, 10, 100, 1e4, 1e5)).toBe(1);
    expect(band(1e6, 10, 100, 1e4, 1e5)).toBe(0);
    const mid = band(31.6, 10, 100, 1e4, 1e5);
    expect(mid).toBeGreaterThan(0.4);
    expect(mid).toBeLessThan(0.6);
  });
});
