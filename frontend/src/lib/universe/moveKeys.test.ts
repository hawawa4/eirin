import { describe, expect, it } from "vitest";
import { MoveKeys } from "./moveKeys";

describe("MoveKeys", () => {
  it("combines what is held", () => {
    const k = new MoveKeys();
    expect(k.press("KeyW", false)).toBe(true);
    k.press("KeyA", true);
    k.press("ArrowRight", true);
    expect(k.steer).toEqual({ x: -1, y: 0, z: 1, boost: true });
    expect(k.turn).toEqual({ x: 1, y: 0 });
    k.lift("KeyW", false);
    expect(k.steer).toEqual({ x: -1, y: 0, z: 0, boost: false });
  });

  it("cancels opposite keys and ignores others", () => {
    const k = new MoveKeys();
    k.press("KeyW", false);
    k.press("KeyS", false);
    expect(k.steer.z).toBe(0);
    expect(k.press("KeyQ", false)).toBe(false);
  });

  it("starts and ends warp with Shift alone", () => {
    const k = new MoveKeys();
    k.press("KeyW", false);
    expect(k.press("ShiftLeft", true)).toBe(false);
    expect(k.steer.boost).toBe(true);
    expect(k.lift("ShiftLeft", false)).toBe(true);
    expect(k.steer).toEqual({ x: 0, y: 0, z: 1, boost: false });
  });

  it("forgets everything when the window loses the keyboard", () => {
    const k = new MoveKeys();
    k.press("KeyW", true);
    k.clear();
    expect(k.steer).toEqual({ x: 0, y: 0, z: 0, boost: false });
  });
});
