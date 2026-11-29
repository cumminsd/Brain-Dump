import { describe, expect, it, vi } from "vitest";
import { createShikiHighlighterAdapter } from "./highlighter";

describe("createShikiHighlighterAdapter", () => {
  it("retries loading after a transient failure instead of caching the rejection", async () => {
    const highlighter = {
      loadLanguage: vi.fn().mockResolvedValue(undefined),
      codeToTokensBase: vi.fn().mockReturnValue([[{ content: "x", color: "#fff" }]]),
    };
    const load = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue(highlighter);
    const adapter = createShikiHighlighterAdapter("github-dark", load as never);
    await expect(adapter.highlightTokens("x", "typescript")).rejects.toThrow("offline");
    await expect(adapter.highlightTokens("x", "typescript")).resolves.toEqual([
      [{ content: "x", color: "#fff", type: "shiki" }],
    ]);
    expect(load).toHaveBeenCalledTimes(2);
  });
});
