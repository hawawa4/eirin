import { describe, expect, it } from "vitest";
import { eqToGal } from "../universe/coords";
import data from "../universe/data/constellations.json";
import { buildFigures, eachName, nameRankFor, traceFigures, traceStars } from "./constellations";
import { project, type Viewport } from "./projection";
import { eqVector } from "./skyVectors";

type Seg = [number, number, number, number];

function trace(vp: Viewport, segments: Float64Array): Seg[] {
  const out: Seg[] = [];
  let from: [number, number] = [0, 0];
  traceFigures(
    { moveTo: (x, y) => (from = [x, y]), lineTo: (x, y) => out.push([...from, x, y]) },
    vp,
    segments,
  );
  return out;
}

const segment = (ra0: number, dec0: number, ra1: number, dec1: number) =>
  Float64Array.from([...eqVector(ra0, dec0), ...eqVector(ra1, dec1)]);

const VP: Viewport = { ra: 0, dec: 0, ppd: 10, w: 1000, h: 800 };

describe("traceFigures", () => {
  it("projects the ends like the rest of the atlas, across RA 0h", () => {
    const [s] = trace(VP, segment(355, -3, 8, 12));
    const a = project(VP, 355, -3)!;
    const b = project(VP, 8, 12)!;
    [...a, ...b].forEach((v, i) => expect(s[i]).toBeCloseTo(v, 6));
  });

  it("projects around a pole", () => {
    const vp = { ...VP, ra: 120, dec: 89.9 };
    const [s] = trace(vp, segment(10, 85, 190, 85));
    const a = project(vp, 10, 85)!;
    const b = project(vp, 190, 85)!;
    [...a, ...b].forEach((v, i) => expect(s[i]).toBeCloseTo(v, 6));
  });

  it("cuts a segment that goes behind the view, keeping its direction", () => {
    const [s] = trace(VP, segment(0, 0, 45, 0));
    const [t] = trace({ ...VP, ppd: 100 }, segment(0, 0, 45, 0));
    expect(s).toEqual([500, 400, expect.closeTo(500 - 572.96, 1), 400]);
    expect(t[1]).toBeCloseTo(400);
    expect(t[3]).toBeCloseTo(400);
    expect(t[2]).toBeLessThan(0);
    expect(t[2]).toBeGreaterThan(-5000);
  });

  it("keeps a segment that crosses the view with both ends far outside", () => {
    const vp = { ...VP, ra: 100, dec: 20, ppd: 4000 };
    const [s] = trace(vp, segment(100, 0, 100, 40));
    expect(s[0]).toBeCloseTo(500);
    expect(s[2]).toBeCloseTo(500);
    expect(Math.max(s[1], s[3])).toBeGreaterThan(800);
    expect(Math.min(s[1], s[3])).toBeLessThan(0);
  });

  it("drops what is behind or beside the view", () => {
    expect(trace(VP, segment(180, 0, 190, 5))).toEqual([]);
    expect(trace({ ...VP, ppd: 1000 }, segment(3, -1, 3, 1))).toEqual([]);
  });
});

describe("the shipped figures", () => {
  const figures = buildFigures(data);

  it("run along Orion's belt", () => {
    // Alnitak, Alnilam, Mintaka (J2000)
    const vp = { ...VP, ra: 84.05, dec: -1.2, ppd: 100 };
    const ends = trace(vp, figures.segments).flatMap(([a, b, c, d]) => [
      [a, b],
      [c, d],
    ]);
    for (const [ra, dec] of [
      [85.19, -1.943],
      [84.053, -1.202],
      [83.002, -0.299],
    ]) {
      const p = project(vp, ra, dec)!;
      const gap = Math.min(...ends.map(([x, y]) => Math.hypot(x - p[0], y - p[1])));
      expect(gap).toBeLessThan(3);
    }
  });

  it("have finite, bounded coordinates in every direction and at every zoom", () => {
    for (const ppd of [0.3, 3, 30, 800, 8000]) {
      for (let ra = 0; ra < 360; ra += 30) {
        for (const dec of [-89.9, -45, 0, 45, 89.9]) {
          for (const s of trace({ ra, dec, ppd, w: 1920, h: 1080 }, figures.segments)) {
            for (const v of s) expect(Math.abs(v)).toBeLessThan(400_000);
          }
        }
      }
    }
  });

  it("have no segment too long for the cut behind the view", () => {
    const s = figures.segments;
    for (let i = 0; i < s.length; i += 6) {
      const dot = s[i] * s[i + 3] + s[i + 1] * s[i + 4] + s[i + 2] * s[i + 5];
      expect(dot).toBeGreaterThan(Math.cos((50 * Math.PI) / 180));
    }
  });

  it("are named near their stars, the best known first", () => {
    const shown = (vp: Viewport) => {
      const names: string[] = [];
      eachName(vp, figures.names, (text) => names.push(text));
      return names;
    };
    expect(shown({ ...VP, ra: 84, dec: 0, ppd: 30 })).toContain("ORION");
    expect(shown({ ...VP, ra: 84, dec: 0, ppd: 30 })).not.toContain("SCORPIUS");
    expect(nameRankFor(3)).toBe(1);
    expect(shown({ ...VP, ra: 84, dec: -10, ppd: 5 })).not.toContain("LEPUS");
    expect(shown({ ...VP, ra: 84, dec: -10, ppd: 20 })).toContain("LEPUS");
  });
});

describe("traceStars", () => {
  it("dots each star in view once, where the atlas has it", () => {
    const at = (ra: number, dec: number) => {
      const { l, b } = eqToGal(ra, dec);
      return [l, b];
    };
    const hub = at(1, 2);
    const lines = [
      [...at(355, 0), ...hub, ...at(10, -5)],
      [...hub, ...at(180, 0)],
    ];
    const { stars } = buildFigures({ lines, names: [] });
    const dots: [number, number][] = [];
    traceStars({ moveTo: () => {}, arc: (x, y) => dots.push([x, y]) }, VP, stars, 1);
    expect(dots).toHaveLength(3); // the hub once, the far side not at all
    const p = project(VP, 1, 2)!;
    expect(dots[1][0]).toBeCloseTo(p[0], 3);
    expect(dots[1][1]).toBeCloseTo(p[1], 3);
  });
});
