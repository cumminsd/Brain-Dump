import { EditorState, Text } from "@codemirror/state";
import { describe, expect, it } from "vitest";
import {
  findProtectedEventsFooterSpan,
  getFrontmatterBodyStart,
  parseFooterLinkedEvents,
  protectedEventsFooterSpanField,
  sortLinkedEventsNewestFirst,
  updateFenceState,
  type FenceState,
} from "./eventsFooterParser";

describe("eventsFooterParser", () => {
  describe("updateFenceState", () => {
    it("tracks backtick and tilde fences and ignores inline backticks in info string", () => {
      const state: FenceState = { inFence: false, fenceChar: "", fenceLen: 0 };

      expect(updateFenceState("```ts", state)).toBe(true);
      expect(state.inFence).toBe(true);
      expect(updateFenceState("~~~", state)).toBe(false);
      expect(state.inFence).toBe(true);
      expect(updateFenceState("```", state)).toBe(true);
      expect(state.inFence).toBe(false);

      expect(updateFenceState("```inline`backtick", state)).toBe(false);
      expect(state.inFence).toBe(false);

      expect(updateFenceState("~~~~markdown", state)).toBe(true);
      expect(state.inFence).toBe(true);
      expect(updateFenceState("~~~", state)).toBe(false);
      expect(state.inFence).toBe(true);
      expect(updateFenceState("~~~~", state)).toBe(true);
      expect(state.inFence).toBe(false);
    });
  });

  describe("findProtectedEventsFooterSpan", () => {
    it("locates marker-delimited footer span and ignores markers inside code fences", () => {
      const doc = Text.of([
        "# Note",
        "```md",
        "<!-- braindump:events:start -->",
        "## Events",
        "<!-- braindump:events:end -->",
        "```",
        "",
        "<!-- braindump:events:start -->",
        "## Events",
        "- [[events/2026-12-01T10-00-00.md|Kickoff]]",
        "<!-- braindump:events:end -->",
      ]);

      const span = findProtectedEventsFooterSpan(doc);
      expect(span).not.toBeNull();
      expect(doc.sliceString(span!.from, span!.to)).toBe(
        [
          "<!-- braindump:events:start -->",
          "## Events",
          "- [[events/2026-12-01T10-00-00.md|Kickoff]]",
          "<!-- braindump:events:end -->",
        ].join("\n"),
      );
    });

    it("locates ## Events heading with preceding --- and stops before next ## heading outside fences", () => {
      const doc = Text.of([
        "# Note",
        "Body",
        "---",
        "",
        "## Events",
        "- [[events/2026-12-01T10-00-00.md|Kickoff]]",
        "```md",
        "## Not a section break",
        "```",
        "## References",
        "Other text",
      ]);

      const span = findProtectedEventsFooterSpan(doc);
      expect(span).not.toBeNull();
      expect(doc.sliceString(span!.from, span!.to)).toBe(
        [
          "---",
          "",
          "## Events",
          "- [[events/2026-12-01T10-00-00.md|Kickoff]]",
          "```md",
          "## Not a section break",
          "```",
        ].join("\n"),
      );
    });

    it("returns null when no footer exists", () => {
      const doc = Text.of(["# Plain Note", "Just body text."]);
      expect(findProtectedEventsFooterSpan(doc)).toBeNull();
    });
  });

  describe("protectedEventsFooterSpanField", () => {
    it("caches and updates the protected span on document changes", () => {
      const state = EditorState.create({
        doc: "# Note\n\n<!-- braindump:events:start -->\n## Events\n<!-- braindump:events:end -->",
        extensions: [protectedEventsFooterSpanField],
      });
      const initialSpan = state.field(protectedEventsFooterSpanField);
      expect(initialSpan).not.toBeNull();

      const nextState = state.update({ changes: { from: 0, to: 0, insert: "Prefix\n" } }).state;
      const updatedSpan = nextState.field(protectedEventsFooterSpanField);
      expect(updatedSpan).toEqual({
        from: initialSpan!.from + 7,
        to: initialSpan!.to + 7,
      });
    });
  });

  describe("parseFooterLinkedEvents & sortLinkedEventsNewestFirst", () => {
    it("parses event links, normalizes .md, extracts timestamps, and sorts newest first", () => {
      const raw = [
        "<!-- braindump:events:start -->",
        "## Events",
        "- [[events/2024-01-01T09-00-00|2024-01-01 09:00 — Old Event]]",
        "* [[events/2026-12-06T14-30-00.md|2026-12-06 14:30 — New Event]]",
        "Not a link",
        "<!-- braindump:events:end -->",
      ].join("\n");

      const parsed = parseFooterLinkedEvents(raw);
      expect(parsed).toEqual([
        {
          id: "events/2024-01-01T09-00-00.md",
          path: "events/2024-01-01T09-00-00.md",
          title: "Old Event",
          createdAt: "2024-01-01T09:00:00",
        },
        {
          id: "events/2026-12-06T14-30-00.md",
          path: "events/2026-12-06T14-30-00.md",
          title: "New Event",
          createdAt: "2026-12-06T14:30:00",
        },
      ]);

      const sorted = sortLinkedEventsNewestFirst(parsed);
      expect(sorted.map((e) => e.title)).toEqual(["New Event", "Old Event"]);
    });
  });

  describe("getFrontmatterBodyStart", () => {
    it("returns frontmatter byte offset when present and 0 otherwise", () => {
      const withFm = "---\ntitle: Test\n---\nBody";
      expect(getFrontmatterBodyStart(withFm)).toBe("---\ntitle: Test\n---\n".length);
      expect(getFrontmatterBodyStart("# No frontmatter")).toBe(0);
    });
  });
});
