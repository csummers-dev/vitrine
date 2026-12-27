import { describe, expect, it } from "vitest";
import { cameraName } from "../photo";

describe("cameraName", () => {
  it("names the make once", () => {
    expect(cameraName("Canon", "Canon EOS R6")).toBe("Canon EOS R6");
    expect(cameraName("NIKON CORPORATION", "NIKON Z 6")).toBe("NIKON Z 6");
  });

  it("keeps a make the model leaves out", () => {
    expect(cameraName("Apple", "iPhone 15 Pro")).toBe("Apple iPhone 15 Pro");
    expect(cameraName("SONY", "ILCE-7M4 ")).toBe("SONY ILCE-7M4");
  });

  it("copes with either one missing", () => {
    expect(cameraName("Canon", undefined)).toBe("Canon");
    expect(cameraName(undefined, "X100V")).toBe("X100V");
    expect(cameraName(undefined, undefined)).toBe("");
  });
});
