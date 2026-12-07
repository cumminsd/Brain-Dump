import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { findMatchOffsets, renderHighlightedText } from "./highlightText";

describe("highlightText", () => {
  describe("findMatchOffsets", () => {
    it("returns empty array for empty text or query", () => {
      expect(findMatchOffsets("", "abc", false)).toEqual([]);
      expect(findMatchOffsets("abc", "", false)).toEqual([]);
    });

    it("finds non-overlapping matches with case sensitivity option", () => {
      expect(findMatchOffsets("Foo foo fOO", "foo", false)).toEqual([
        { from: 0, to: 3 },
        { from: 4, to: 7 },
        { from: 8, to: 11 },
      ]);
      expect(findMatchOffsets("Foo foo fOO", "foo", true)).toEqual([{ from: 4, to: 7 }]);
      expect(findMatchOffsets("aaaa", "aa", false)).toEqual([
        { from: 0, to: 2 },
        { from: 2, to: 4 },
      ]);
    });
  });

  describe("renderHighlightedText", () => {
    it("returns plain text when there are no matches", () => {
      expect(renderHighlightedText("Hello world", "xyz", false, null)).toBe("Hello world");
    });

    it("wraps matches in <mark> elements and marks the active match", () => {
      const { container } = render(
        <div>{renderHighlightedText("One okta, two OKTA", "okta", false, 1)}</div>,
      );
      const marks = container.querySelectorAll("mark");
      expect(marks).toHaveLength(2);
      expect(marks[0].textContent).toBe("okta");
      expect(marks[0].className).toBe("bd-search-match");
      expect(marks[1].textContent).toBe("OKTA");
      expect(marks[1].className).toBe("bd-search-match bd-search-match-active");
    });
  });
});
