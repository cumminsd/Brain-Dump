import { describe, expect, it } from "vitest";
import { clamp, DEFAULT_ZOOM, MAX_ZOOM, MIN_ZOOM, zoomIn, zoomOut } from "./zoom";

describe("zoom", () => {
  it("defaults to 1", () => expect(DEFAULT_ZOOM).toBe(1));
  it("steps in and out by 0.25", () => {
    expect(zoomIn(1)).toBe(1.25);
    expect(zoomOut(1)).toBe(0.75);
  });
  it("clamps to bounds", () => {
    expect(zoomIn(MAX_ZOOM)).toBe(MAX_ZOOM);
    expect(zoomOut(MIN_ZOOM)).toBe(MIN_ZOOM);
  });
  it("clamp keeps value within range", () => {
    expect(clamp(5, 1, 3)).toBe(3);
    expect(clamp(0, 1, 3)).toBe(1);
    expect(clamp(2, 1, 3)).toBe(2);
  });
});
