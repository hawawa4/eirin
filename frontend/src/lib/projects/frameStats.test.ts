import { describe, expect, it } from "vitest";
import type { FrameStat } from "$models/app";
import { applyFilters, cutValue, histogram, withWeightedFwhm, type Keep } from "./frameStats";

const ALL: Keep = { roundness: 100, wfwhm: 100, background: 100, stars: 100 };

function stat(over: Partial<FrameStat> = {}): FrameStat {
  return { set: "", fwhm: 4, roundness: 0.9, background: 0.05, stars: 300, regStars: 200, ...over };
}

describe("cutValue", () => {
  const v = [280, 460, 460, 610, 35];

  it("keeps the best N%, rounding the number of frames up, as the stacker", () => {
    // Same data as star_count_rejection_ranks_dense_fields_and_keeps_ties (register.rs).
    expect(cutValue(v, 40, "stars")).toBe(460);
    expect(cutValue(v, 99, "stars")).toBe(35);
    expect(cutValue(v, 60, "background")).toBe(460);
  });

  it("is off at 100% and for unusable input", () => {
    for (const pct of [100, 0, NaN]) expect(cutValue(v, pct, "stars")).toBeNull();
    expect(cutValue([], 50, "stars")).toBeNull();
  });
});

describe("applyFilters", () => {
  it("weighs the FWHM by the stars of the best frame of the set", () => {
    const [a, b, c] = withWeightedFwhm([
      stat(),
      stat({ regStars: 100 }),
      stat({ set: "other night", regStars: 100 }),
    ]);
    expect(a.values.wfwhm).toBe(4);
    expect(b.values.wfwhm).toBe(6);
    expect(c.values.wfwhm).toBe(4);
  });

  it("counts a frame once however many filters leave it out", () => {
    const frames = withWeightedFwhm([
      ...Array.from({ length: 9 }, (_, i) => stat({ roundness: 0.9 + i / 1000, background: 0.05 })),
      stat({ roundness: 0.5, background: 0.2 }),
    ]);
    const r = applyFilters(frames, { ...ALL, roundness: 90, background: 90 });
    expect(r.kept).toBe(9);
    expect(r.out.roundness[9] && r.out.background[9]).toBe(true);
    expect(r.cut.roundness).toBeCloseTo(0.9);
    expect(r.cut.stars).toBeNull();
  });

  it("filters each night on its own", () => {
    const night = (set: string, bg: number) =>
      Array.from({ length: 10 }, (_, i) => stat({ set, background: bg + i / 1000 }));
    const frames = withWeightedFwhm([...night("dark", 0.05), ...night("moon", 0.5)]);
    const r = applyFilters(frames, { ...ALL, background: 90 });
    expect(r.out.background.map((o, i) => (o ? i : -1)).filter((i) => i >= 0)).toEqual([9, 19]);
    expect(r.cut.background).toBeNull(); // no single line to draw
  });
});

describe("histogram", () => {
  const no = (n: number) => Array<boolean>(n).fill(false);

  it("puts every frame in a bin and doesn't let one stretch the axis", () => {
    const v = [...Array.from({ length: 100 }, (_, i) => 4 + (i % 10) / 10), 99];
    const h = histogram(v, [...no(100), true], 4.9, 20)!;
    expect(h.hi).toBeLessThan(10);
    expect(h.above).toBe(1);
    expect(h.bins[19].out).toBe(1);
    expect(h.bins.reduce((n, b) => n + b.kept + b.out, 0)).toBe(101);
  });

  it("always shows the cut", () => {
    const v = [...Array.from({ length: 100 }, (_, i) => 4 + (i % 10) / 100), 8, 9];
    const h = histogram(v, no(102), 8, 10)!;
    expect(h.hi).toBeGreaterThanOrEqual(8);
  });

  it("copes with identical values and none", () => {
    const h = histogram([200, 200, 200], no(3), 200, 10)!;
    expect(h.max).toBe(3);
    expect(h.lo).toBeLessThan(200);
    expect(histogram([], [], null, 10)).toBeNull();
  });
});
