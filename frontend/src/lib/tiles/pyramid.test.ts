import { describe, expect, it } from "vitest";
import { drawPlan, tileKey, tileLevel, tileRect, tilesIn, type TileInfo } from "./pyramid";

const info: TileInfo = {
  tiled: true,
  ready: true,
  width: 15126,
  height: 20310,
  tile: 512,
  levels: 3,
  version: "v",
};

describe("tileLevel", () => {
  it("takes the smallest level that is still sharp", () => {
    expect(tileLevel(info, 1)).toBe(0);
    expect(tileLevel(info, 0.6)).toBe(0);
    expect(tileLevel(info, 0.5)).toBe(1);
    expect(tileLevel(info, 0.3)).toBe(1);
    expect(tileLevel(info, 0.25)).toBe(2);
  });
  it("stays within the levels there are", () => {
    expect(tileLevel(info, 8)).toBe(0);
    expect(tileLevel(info, 0.01)).toBe(2);
    expect(tileLevel(info, 0)).toBe(2);
  });
});

describe("tileRect", () => {
  it("cuts the last tiles at the picture's edge", () => {
    expect(tileRect(info, { z: 0, x: 0, y: 0 })).toEqual({ x: 0, y: 0, w: 512, h: 512 });
    expect(tileRect(info, { z: 0, x: 29, y: 39 })).toEqual({ x: 14848, y: 19968, w: 278, h: 342 });
    expect(tileRect(info, { z: 2, x: 7, y: 9 })).toEqual({ x: 14336, y: 18432, w: 790, h: 1878 });
  });
});

describe("tilesIn", () => {
  it("lists the tiles in view, the middle first", () => {
    const t = tilesIn(info, 0, { x: 1024, y: 1024, w: 1536, h: 1536 });
    expect(t).toHaveLength(9);
    expect(t[0]).toEqual({ z: 0, x: 3, y: 3 });
  });
  it("covers every level exactly once", () => {
    for (let z = 0; z < info.levels; z++) {
      const all = tilesIn(info, z, { x: -100, y: -100, w: 99999, h: 99999 });
      const area = all.reduce((sum, t) => {
        const r = tileRect(info, t);
        return sum + r.w * r.h;
      }, 0);
      expect(area).toBe(info.width * info.height);
    }
  });
  it("is empty beside the picture", () => {
    expect(tilesIn(info, 0, { x: 16000, y: 0, w: 500, h: 500 })).toEqual([]);
    expect(tilesIn(info, 0, { x: -900, y: 0, w: 500, h: 500 })).toEqual([]);
  });
});

describe("drawPlan", () => {
  const wanted = [
    { z: 0, x: 4, y: 4 },
    { z: 0, x: 5, y: 4 },
    { z: 0, x: 9, y: 4 },
  ];
  it("draws coarser tiles under the ones still missing", () => {
    const have = new Set(["0/4/4", "1/2/2", "2/2/1", "2/1/1"]);
    expect(drawPlan(info, wanted, (k) => have.has(k)).map(tileKey)).toEqual([
      "2/2/1",
      "1/2/2",
      "0/4/4",
    ]);
  });
  it("draws nothing coarser once all have loaded", () => {
    expect(drawPlan(info, wanted, () => true)).toEqual(wanted);
  });
  it("is empty with nothing loaded", () => {
    expect(drawPlan(info, wanted, () => false)).toEqual([]);
  });
});
