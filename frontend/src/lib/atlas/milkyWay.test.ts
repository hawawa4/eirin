import { describe, expect, it } from "vitest";
import { eqToGal } from "../universe/coords";
import { bandOpacity, buildSkyCube, paintBand, sampleCube, sampleStep } from "./milkyWay";
import { unproject, type Viewport } from "./projection";
import { eqVector, galacticToEqVector } from "./skyVectors";

// A smooth map with a value known everywhere: it varies with both l and b.
const value = (l: number, b: number) =>
  128 + 100 * Math.cos((b * Math.PI) / 180) * Math.cos((l * Math.PI) / 180);
const W = 720;
const H = 360;
const data = new Float32Array(W * H);
for (let y = 0; y < H; y++) {
  for (let x = 0; x < W; x++) {
    data[y * W + x] = value(((x + 0.5) * 360) / W, 90 - ((y + 0.5) * 180) / H);
  }
}
const cube = buildSkyCube({ data, w: W, h: H });

describe("galacticToEqVector", () => {
  it("undoes eqToGal", () => {
    for (const [ra, dec] of [
      [0, 0],
      [266.4, -28.9],
      [192.9, 27.1],
      [83, -89],
    ]) {
      const { l, b } = eqToGal(ra, dec);
      const v = galacticToEqVector(l, b);
      eqVector(ra, dec).forEach((c, i) => expect(v[i]).toBeCloseTo(c, 6));
    }
  });
});

describe("sampleCube", () => {
  it("matches the map in every direction, poles, RA 0h and face edges included", () => {
    for (let ra = 0; ra <= 360; ra += 5) {
      for (let dec = -90; dec <= 90; dec += 5) {
        const { l, b } = eqToGal(ra, dec);
        const [x, y, z] = eqVector(ra, dec);
        expect(Math.abs(sampleCube(cube, x, y, z) - value(l, b))).toBeLessThan(1.5);
      }
    }
  });
});

describe("paintBand", () => {
  it.each<Viewport>([
    { ra: 0, dec: 0, ppd: 6, w: 600, h: 400 },
    { ra: 310, dec: 89.9, ppd: 2, w: 600, h: 400 },
    { ra: 266, dec: -29, ppd: 200, w: 600, h: 400 },
  ])("shows the sky under each pixel (%o)", (vp) => {
    const step = sampleStep(vp.ppd);
    const cols = Math.ceil(vp.w / step);
    const rows = Math.ceil(vp.h / step);
    const rgba = new Uint8ClampedArray(cols * rows * 4);
    const max = paintBand(rgba, cols, rows, step, vp, cube);
    expect(max).toBeGreaterThan(0);
    for (let row = 0; row < rows; row += 7) {
      for (let col = 0; col < cols; col += 7) {
        const { l, b } = eqToGal(...unproject(vp, (col + 0.5) * step, (row + 0.5) * step));
        const got = rgba[(row * cols + col) * 4 + 3];
        expect(Math.abs(got - value(l, b))).toBeLessThan(2);
      }
    }
  });
});

describe("bandOpacity", () => {
  it("fades out in narrow fields", () => {
    expect(bandOpacity(10)).toBe(1);
    expect(bandOpacity(80)).toBeCloseTo(0.5);
    expect(bandOpacity(1000)).toBe(0);
  });
});
