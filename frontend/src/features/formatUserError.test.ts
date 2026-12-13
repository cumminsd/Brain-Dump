import { describe, expect, it } from "vitest";
import { formatUserError } from "./formatUserError";

describe("formatUserError", () => {
  it("formats missing API key / secret errors with actionable Preferences hint", () => {
    const msg = formatUserError(new Error("required secret not found"));
    expect(msg).toContain("API key or secret is missing");
    expect(msg).toContain("Preferences");
  });

  it("formats network timeout errors cleanly", () => {
    const msg = formatUserError(new Error("Post https://api.example.com: context deadline exceeded"));
    expect(msg).toContain("Request timed out");
  });

  it("strips noisy internal package prefixes while keeping context", () => {
    expect(formatUserError(new Error("transcriber: audio file is empty"))).toBe(
      "audio file is empty",
    );
    expect(formatUserError(new Error("ai: model is required"))).toBe("model is required");
  });

  it("handles non-Error values using fallback", () => {
    expect(formatUserError(null, "Something went wrong")).toBe("Something went wrong");
    expect(formatUserError("plain failure")).toBe("plain failure");
  });
});
