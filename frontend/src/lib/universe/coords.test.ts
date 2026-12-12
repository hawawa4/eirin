import { describe, expect, it } from "vitest";
import { dir, eqToGal, formatLy, lb } from "./coords";

describe("dir", () => {
  it("points +X at the Galactic Center, −Z at l = 90°, +Y at the pole", () => {
    const c = dir(0, 0);
    expect(c[0]).toBeCloseTo(1);
    expect(dir(90, 0)[2]).toBeCloseTo(-1);
    expect(dir(0, 90)[1]).toBeCloseTo(1);
  });

  it("round-trips through lb", () => {
    for (const [l, b] of [
      [0, 0],
      [121.17, -21.57],
      [300, 45],
    ]) {
      const got = lb(dir(l, b));
      expect(got.l).toBeCloseTo(l);
      expect(got.b).toBeCloseTo(b);
    }
  });
});

describe("eqToGal", () => {
  it("matches known objects (as the Go transform does)", () => {
    const gc = eqToGal(266.41683, -29.00781);
    expect(Math.min(gc.l, 360 - gc.l)).toBeLessThan(0.1);
    expect(gc.b).toBeCloseTo(-0.046, 2);
    const m31 = eqToGal(10.68471, 41.26875);
    expect(m31.l).toBeCloseTo(121.174, 2);
    expect(m31.b).toBeCloseTo(-21.573, 2);
    expect(eqToGal(192.85948, 27.12825).b).toBeCloseTo(90, 3);
  });
});

describe("formatLy", () => {
  it("picks a unit", () => {
    expect(formatLy(444)).toBe("444 ly");
    expect(formatLy(8.6)).toBe("8.6 ly");
    expect(formatLy(24_200)).toBe("24.2 kly");
    expect(formatLy(2_530_000)).toBe("2.53 Mly");
    expect(formatLy(1.07e9)).toBe("1.07 Gly");
    expect(formatLy(0)).toBe("unknown");
  });
});
