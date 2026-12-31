import { describe, expect, it } from "vitest";
import type * as app from "$models/app";
import {
  footprintCorners,
  imageInView,
  imageMap,
  piecesNeeded,
  pixelToSky,
  skyToPixel,
} from "./footprint";
import type { Viewport } from "./projection";

/** The Orion mosaic: 15° × 21° at 3.67″ per pixel. */
const mosaic = { ra: 81.6, dec: 0.8, pixelScale: 3.67, rotation: 0 } as app.AtlasIndexEntry;
const size = { width: 15126, height: 20310 };
const view = (over: Partial<Viewport> = {}): Viewport => ({
  ra: 81.6,
  dec: 0.8,
  ppd: 40,
  w: 1600,
  h: 900,
  ...over,
});

describe("skyToPixel", () => {
  it("undoes pixelToSky, at any rotation", () => {
    for (const rot of [0, 37, 180, -90]) {
      const p = skyToPixel(mosaic, rot, ...pixelToSky(mosaic, rot, 5200, -8100));
      expect(p![0]).toBeCloseTo(5200, 3);
      expect(p![1]).toBeCloseTo(-8100, 3);
    }
  });
});

describe("piecesNeeded", () => {
  const pieces = (vp: Viewport, sz = size) => piecesNeeded(footprintCorners(vp, mosaic, sz, 0)!);

  it("is one for an ordinary picture, wherever it is in the view", () => {
    expect(pieces(view({ ppd: 800, ra: 82 }), { width: 1920, height: 1080 })).toBe(1);
  });
  it("places every piece of a wide mosaic to within a pixel", () => {
    const vp = view({ ppd: 980, ra: 85, dec: 6 });
    const n = pieces(vp);
    expect(n).toBeGreaterThan(8);
    const at = imageMap(vp, mosaic, size, 0);
    for (let i = 0; i < n; i += 3) {
      const [tl, tr, bl, mid] = [
        at(i / n, i / n)!,
        at((i + 1) / n, i / n)!,
        at(i / n, (i + 1) / n)!,
        at((i + 0.5) / n, (i + 0.5) / n)!,
      ];
      expect(Math.abs((tr[0] + bl[0]) / 2 - mid[0])).toBeLessThan(1);
      expect(Math.abs((tr[1] + bl[1]) / 2 - mid[1])).toBeLessThan(1);
      expect(tl[0]).toBeLessThan(tr[0]);
    }
  });
});

describe("imageInView", () => {
  it("is the whole picture when zoomed out", () => {
    expect(imageInView(view({ ppd: 10 }), mosaic, size, 0)).toEqual({ x: 0, y: 0, w: 1, h: 1 });
  });
  it("is the part around the view's centre when zoomed in", () => {
    const [ra, dec] = pixelToSky(mosaic, 0, 3000, 4000);
    const r = imageInView(view({ ppd: 981, ra, dec }), mosaic, size, 0);
    expect(r.x + r.w / 2).toBeCloseTo(0.5 + 3000 / size.width, 2);
    expect(r.y + r.h / 2).toBeCloseTo(0.5 + 4000 / size.height, 2);
    expect(r.w * size.width).toBeGreaterThan(1500);
    expect(r.w * size.width).toBeLessThan(1900);
  });
  it("is empty when the picture is out of view", () => {
    const r = imageInView(view({ ppd: 981, dec: 20 }), mosaic, size, 0);
    expect(r.h).toBe(0);
  });
});
