import { describe, expect, it } from "vitest";
import type { FrameStat } from "$models/app";
import {
  applyFilters,
  cutValue,
  goodness,
  rank,
  valueAt,
  withWeightedFwhm,
  type Keep,
} from "./frameStats";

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

describe("rank", () => {
  const ranked = (metric: "background" | "stars", keep: Partial<Keep>, stats: FrameStat[]) => {
    const frames = withWeightedFwhm(stats);
    const r = applyFilters(frames, { ...ALL, ...keep });
    return rank(frames, metric, r.out[metric], r.cut[metric]);
  };

  it("sorts best first, whichever way the metric goes, with the cut at the percentage", () => {
    const stats = [3, 1, 4, 2, 5].map((n) => stat({ background: n / 100, stars: n * 100 }));
    const bg = ranked("background", { background: 80 }, stats)!;
    expect(bg.sets).toEqual([{ values: [0.01, 0.02, 0.03, 0.04, 0.05], kept: 4 }]);
    expect(bg.kept).toBeCloseTo(0.8);
    expect(ranked("stars", {}, stats)!.sets[0].values[0]).toBe(500);
    expect(ranked("stars", {}, stats)!.kept).toBe(1);
  });

  it("doesn't let one frame stretch the value axis, but always shows the cut", () => {
    const stats = [
      ...Array.from({ length: 100 }, (_, i) => stat({ background: 0.04 + (i % 10) / 1000 })),
      stat({ background: 0.3 }),
      stat({ background: 0.9 }),
    ];
    expect(ranked("background", { background: 98 }, stats)!.hi).toBeLessThan(0.1);
    expect(ranked("background", { background: 99 }, stats)!.hi).toBeCloseTo(0.3);
  });

  it("ranks each night on its own", () => {
    const night = (set: string, bg: number) =>
      Array.from({ length: 10 }, (_, i) => stat({ set, background: bg + i / 1000 }));
    const r = ranked("background", { background: 90 }, [...night("a", 0.05), ...night("b", 0.5)])!;
    expect(r.sets.map((s) => s.kept)).toEqual([9, 9]);
    expect(r.kept).toBeCloseTo(0.9);
  });

  it("draws every metric falling from best to worst", () => {
    const stats = [3, 1, 4, 2, 5].map((n) => stat({ background: n / 100, stars: n * 100 }));
    for (const m of ["background", "stars"] as const) {
      const r = ranked(m, {}, stats)!;
      const heights = r.sets[0].values.map((v) => goodness(r, m, v));
      expect(heights[0]).toBe(1);
      expect(heights[4]).toBe(0);
      expect(heights).toEqual([...heights].sort((a, b) => b - a));
    }
  });

  it("copes with identical values and none", () => {
    const r = ranked("stars", {}, [stat(), stat()])!;
    expect(r.lo).toBeLessThan(300);
    expect(r.hi).toBeGreaterThan(300);
    expect(rank([], "stars", [], null)).toBeNull();
  });
});

describe("valueAt", () => {
  it("is the worst value of the best share", () => {
    const set = { values: [1, 2, 3, 4], kept: 4 };
    expect([0, 0.25, 0.26, 1].map((x) => valueAt(set, x))).toEqual([1, 1, 2, 4]);
  });
});
