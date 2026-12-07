import { describe, expect, it } from "vitest";
import { isSafeExternalUrl } from "./urlSafety";

describe("isSafeExternalUrl", () => {
  it("allows http and https URLs", () => {
    expect(isSafeExternalUrl("https://example.com/path?q=1")).toBe(true);
    expect(isSafeExternalUrl("http://localhost:8080")).toBe(true);
  });

  it("rejects unsafe schemes and malformed URLs", () => {
    expect(isSafeExternalUrl("javascript:alert(1)")).toBe(false);
    expect(isSafeExternalUrl("data:text/html,<script>alert(1)</script>")).toBe(false);
    expect(isSafeExternalUrl("file:///etc/passwd")).toBe(false);
    expect(isSafeExternalUrl("vbscript:msgbox(1)")).toBe(false);
    expect(isSafeExternalUrl("not a url")).toBe(false);
    expect(isSafeExternalUrl("")).toBe(false);
  });
});
