import { describe, expect, it } from "vitest";
import type * as app from "$models/app";
import { describeFrame, exposureText, formatDuration, parseFrameName } from "./frameInfo";

const exposureOf = (f: Partial<app.LibraryFrame>) =>
  describeFrame({
    telescope: "",
    filter: "",
    dateObs: "",
    object: "",
    ...f,
  } as app.LibraryFrame).rows.find(([label]) => label === "Exposure")?.[1];

describe("exposure", () => {
  it("reads both ways file names say it", () => {
    for (const name of ["PROCESSED_C_51_845x20sec_2026-10-29.fit", "C_51_845x20s_2026-10-29.png"]) {
      expect(parseFrameName(name)).toMatchObject({ subs: 845, subExposure: 20 });
    }
  });

  it("takes the header's total over the name's", () => {
    const f = { fileName: "M_96_186x10sec.fit", expTime: 10, livetime: 3600, stackCount: 186 };
    expect(exposureOf(f)).toBe("186 subs = 1 h");
    expect(exposureOf({ ...f, livetime: 1860 })).toBe("186 × 10 s = 31 min");
    expect(exposureOf({ ...f, livetime: 0 })).toBe("186 × 10 s = 31 min");
  });

  it("says nothing when it isn't known", () => {
    expect(exposureOf({ fileName: "Lunar.jpg", expTime: 0, livetime: 0 })).toBeUndefined();
    expect(exposureText({ subs: 0, subExposure: 0, exposure: 0 })).toBeUndefined();
  });

  it("never says 60 minutes", () => {
    expect(formatDuration(7190)).toBe("2 h");
    expect(formatDuration(40360)).toBe("11 h 13 min");
  });
});
