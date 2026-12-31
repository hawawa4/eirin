import { describe, expect, it } from "vitest";
import { ShownPictures } from "./shownPictures.svelte";

describe("ShownPictures", () => {
  it("adds without taking anything away", () => {
    const s = new ShownPictures();
    s.pick("a");
    s.pick("b");
    expect(s.paths).toEqual(["a", "b"]);
    expect(s.selected).toBe("b");
    s.pick("a"); // already shown: to the front
    expect(s.paths).toEqual(["b", "a"]);
    s.toBack("a");
    expect(s.paths).toEqual(["a", "b"]);
  });

  it("shows every picture at a clicked spot", () => {
    const s = new ShownPictures();
    expect(s.shownByClick(["a", "b"])).toEqual(["a", "b"]);
    s.show(["a"]);
    expect(s.shownByClick(["a", "b"])).toEqual(["b"]);
  });

  it("leaves a picture the user hid hidden while another covers the spot", () => {
    const s = new ShownPictures();
    s.show(["a", "b"]);
    s.hide("b");
    expect(s.shownByClick(["a", "b"])).toEqual([]);
    s.hide("a");
    expect(s.shownByClick(["a", "b"])).toEqual(["a", "b"]);
    s.show(["b"]); // shown again: no longer set aside
    s.show(["a"]);
    expect(s.shownByClick(["a", "b"])).toEqual([]);
  });

  it("goes back to the mosaic after showing everything", () => {
    const s = new ShownPictures();
    s.show(["b", "a"]);
    s.showAll(["a", "b", "c", "d"]);
    expect(s.paths).toEqual(["c", "d", "b", "a"]);
    s.restore();
    expect(s.paths).toEqual(["b", "a"]);
  });

  it("drops pictures that are gone", () => {
    const s = new ShownPictures();
    s.show(["a"]);
    s.pick("b");
    s.keep(new Set(["a"]));
    expect(s.paths).toEqual(["a"]);
    expect(s.selected).toBeNull();
  });
});
