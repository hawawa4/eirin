import { describe, expect, it } from "vitest";
import { applyStretch, computeStretch } from "./stretchPreview";

const stats = [
  { median: 0.031, sigma: 0.007 },
  { median: 0.028, sigma: 0.007 },
  { median: 0.0015, sigma: 0.002 },
];
const balance = [1, 1.1, 16];

describe("computeStretch", () => {
  it("leaves a finished picture's values untouched when linear", () => {
    const p = computeStretch(stats, balance, 0, true);
    for (const v of [0, 0.0015, 0.031, 0.7, 1]) expect(applyStretch(p, 2, v)).toBe(v);
  });

  it("keeps the black point of other frames", () => {
    expect(computeStretch(stats, balance, 0).shadows).toBeGreaterThan(0);
  });

  it("stretches a finished picture when asked to", () => {
    expect(computeStretch(stats, balance, 2, true)).toEqual(computeStretch(stats, balance, 2));
  });
});
