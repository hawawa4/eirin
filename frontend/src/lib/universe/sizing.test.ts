import { describe, expect, it } from "vitest";
import {
  PHOTO_MAX,
  edgePoint,
  nearestDistances,
  overlaps,
  photoAlpha,
  photoSize,
  ringRadius,
  travelAlpha,
} from "./sizing";

describe("ringRadius", () => {
  it("grows with hours within 8–22 px", () => {
    expect(ringRadius(0)).toBe(8);
    expect(ringRadius(4)).toBeCloseTo(13.4);
    expect(ringRadius(1000)).toBe(22);
  });
});

describe("photos", () => {
  it("take 60% of the room to the nearest neighbour, capped", () => {
    expect(photoSize(100)).toBe(60);
    expect(photoSize(10_000)).toBe(PHOTO_MAX);
  });

  it("fade in between 40 and 70 px", () => {
    expect(photoAlpha(30)).toBe(0);
    expect(photoAlpha(80)).toBe(1);
    expect(photoAlpha(55)).toBeCloseTo(0.5);
  });

  it("hide while the targets travel", () => {
    expect(travelAlpha(0)).toBe(1);
    expect(travelAlpha(0.5)).toBe(0);
    expect(travelAlpha(1)).toBe(1);
  });
});

describe("nearestDistances", () => {
  it("finds each point's nearest neighbour", () => {
    const d = nearestDistances([
      [0, 0],
      [3, 4],
      [100, 0],
    ]);
    expect(d[0]).toBe(5);
    expect(d[1]).toBe(5);
    expect(d[2]).toBeCloseTo(Math.hypot(97, 4));
  });

  it("gives a lone point all the room", () => {
    expect(nearestDistances([[10, 10]])).toEqual([Infinity]);
  });

  it("treats far-apart points as having a cell and a half of room", () => {
    const d = nearestDistances(
      [
        [0, 0],
        [5000, 5000],
      ],
      100,
    );
    expect(d).toEqual([150, 150]);
  });
});

describe("overlaps", () => {
  it("detects overlapping rectangles", () => {
    expect(overlaps({ x: 0, y: 0, w: 10, h: 10 }, { x: 5, y: 5, w: 10, h: 10 })).toBe(true);
    expect(overlaps({ x: 0, y: 0, w: 10, h: 10 }, { x: 50, y: 0, w: 10, h: 10 })).toBe(false);
  });
});

describe("edgePoint", () => {
  it("puts chips on the screen edge toward the target", () => {
    expect(edgePoint(800, 600, 1, 0, 20)).toEqual({ x: 780, y: 300 });
    expect(edgePoint(800, 600, 0, -5, 20)).toEqual({ x: 400, y: 20 });
    const p = edgePoint(800, 600, 1, 1, 0);
    expect(p).toEqual({ x: 700, y: 600 });
  });
});
