import { describe, expect, it } from "vitest";
import type * as app from "$models/app";
import { framesAt, framesCovering, type AtlasScene } from "./scene";

const entry = (name: string, ra: number, dec: number) =>
  ({
    nasPath: name,
    name,
    object: name,
    ra,
    dec,
    pixelScale: 3.6,
    rotation: 0,
  }) as app.AtlasIndexEntry;

// 1° squares, except the 5° mosaic: two versions of one picture, a neighbour
// that overlaps them, and a mosaic under all three.
const a1 = entry("a1", 10, 0);
const a2 = entry("a2", 10, 0);
const next = entry("next", 10.8, 0);
const mosaic = entry("mosaic", 10, 0);
const frames = [mosaic, a1, a2, next];

const scene = (over: Partial<AtlasScene> = {}) =>
  ({
    vp: { ra: 10, dec: 0, ppd: 100, w: 1000, h: 800 },
    frames,
    shown: [],
    outlines: true,
    size: (p: string) =>
      p === "mosaic" ? { width: 5000, height: 5000 } : { width: 1000, height: 1000 },
    rotation: () => 0,
    ...over,
  }) as unknown as AtlasScene;
const names = (list: app.AtlasIndexEntry[]) => list.map((e) => e.name);

describe("framesAt", () => {
  it("finds every frame at the point, smallest first", () => {
    expect(names(framesAt(scene(), 500, 400))).toEqual(["a2", "a1", "mosaic"]);
    // East is left: 0.45° towards the neighbour both overlap.
    expect(names(framesAt(scene(), 455, 400))).toEqual(["next", "a2", "a1", "mosaic"]);
  });

  it("puts shown frames first, topmost first", () => {
    expect(names(framesAt(scene({ shown: [a1, mosaic] }), 500, 400))).toEqual([
      "mosaic",
      "a1",
      "a2",
    ]);
  });

  it("sees only shown frames when the outlines are off", () => {
    expect(names(framesAt(scene({ outlines: false, shown: [a1] }), 500, 400))).toEqual(["a1"]);
  });

  it("takes the nearest marker, with the other version of the same picture", () => {
    const far = scene({
      vp: { ra: 10, dec: 0, ppd: 1, w: 1000, h: 800 },
      frames: [a1, a2, entry("b", 13, 0)],
    });
    expect(names(framesAt(far, 502, 400))).toEqual(["a2", "a1"]);
  });

  it("finds nothing in empty sky", () => {
    expect(framesAt(scene(), 990, 400)).toEqual([]);
  });
});

describe("framesCovering", () => {
  it("lists the frames over a point, in a fixed order whatever is on top", () => {
    expect(names(framesCovering(scene(), 10, 0))).toEqual(["a1", "a2", "mosaic"]);
    expect(names(framesCovering(scene({ shown: [a2, a1] }), 10, 0))).toEqual([
      "a1",
      "a2",
      "mosaic",
    ]);
  });
});
