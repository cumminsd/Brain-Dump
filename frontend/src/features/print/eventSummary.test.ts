import { describe, expect, it } from "vitest";
import {
  buildEventExcerpt,
  formatPrintFilename,
  stripEventsFooter,
  stripFrontmatter,
} from "./eventSummary";

describe("stripFrontmatter", () => {
  it("removes leading YAML frontmatter block", () => {
    const raw = "---\ntitle: Test\ncategory: Meeting\n---\n\n# Heading\nBody";
    expect(stripFrontmatter(raw)).toBe("# Heading\nBody");
  });

  it("leaves markdown without frontmatter untouched", () => {
    const raw = "# Heading\n---\nNot frontmatter";
    expect(stripFrontmatter(raw)).toBe(raw);
  });
});

describe("stripEventsFooter", () => {
  it("removes the managed braindump events footer block", () => {
    const raw = [
      "# Project Alpha",
      "",
      "Notes here.",
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Kickoff]]",
      "<!-- braindump:events:end -->",
    ].join("\n");

    expect(stripEventsFooter(raw)).toBe("# Project Alpha\n\nNotes here.");
  });

  it("removes a ## Events footer section (with optional --- divider) even without HTML comment markers", () => {
    const raw = [
      "# Project Alpha",
      "",
      "Notes here.",
      "",
      "---",
      "",
      "## Events",
      "- [[events/2026-12-06T09-00|2026-12-06 09:00 — Kickoff]]",
      "- [[events/2026-12-07T10-00|2026-12-07 10:00 — Follow-up]]",
    ].join("\n");

    expect(stripEventsFooter(raw)).toBe("# Project Alpha\n\nNotes here.");
  });

  it("does not strip ## Events inside a fenced code block", () => {
    const raw = [
      "# Doc",
      "",
      "```markdown",
      "## Events",
      "- example",
      "```",
    ].join("\n");

    expect(stripEventsFooter(raw)).toBe(raw);
  });
});

describe("buildEventExcerpt", () => {
  it("returns up to maxLines non-empty lines and truncates long excerpts", () => {
    const body = [
      "---",
      "created_at: 2026-12-10T09:00:00",
      "---",
      "# Kickoff",
      "Discussed Q1 roadmap.",
      "- [ ] Send follow-up email [category:: Work]",
      "Line 4",
      "Line 5 should not appear",
    ].join("\n");

    const excerpt = buildEventExcerpt(body, { maxLines: 3, maxChars: 240 });
    expect(excerpt.lines).toEqual([
      "# Kickoff",
      "Discussed Q1 roadmap.",
      "- [ ] Send follow-up email [category:: Work]",
    ]);
    expect(excerpt.truncated).toBe(true);
  });

  it("marks truncated=false when entire body fits", () => {
    const excerpt = buildEventExcerpt("Short note.", { maxLines: 4, maxChars: 240 });
    expect(excerpt.lines).toEqual(["Short note."]);
    expect(excerpt.truncated).toBe(false);
  });
});

describe("formatPrintFilename", () => {
  it("formats Note filename as the note name without .md", () => {
    expect(
      formatPrintFilename({
        kind: "note",
        path: "Notes/Alpha.md",
        title: "Alpha.md",
        markdown: "# Alpha",
        linkedEvents: [],
        sortOrder: "newest",
      }),
    ).toBe("Alpha");
  });

  it("formats Event filename as yyyy-mm-dd hh:mm - Event category - Title", () => {
    expect(
      formatPrintFilename({
        kind: "event",
        path: "events/2026-12-10T14-30.md",
        title: "2026-12-10 14:30",
        createdAt: "2026-12-10T14:30:00",
        category: "online-meeting",
        markdown: "---\ncreated_at: 2026-12-10T14:30:00\n---\n\n# Design Review\n\nNotes",
      }),
    ).toBe("2026-12-10 14:30 - Online Meeting - Design Review");
  });

  it("formats Daily Note filename as yyyy-mm-dd - Daily Note", () => {
    expect(
      formatPrintFilename({
        kind: "daily",
        date: "2026-12-10",
        events: [],
        sortOrder: "oldest",
      }),
    ).toBe("2026-12-10 - Daily Note");
  });
});
