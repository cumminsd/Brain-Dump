import { describe, expect, it } from "vitest";
import { parseTimelineBlock } from "./timelineParser";

describe("parseTimelineBlock", () => {
  it("parses pipe-delimited and colon-delimited bullet/plain timeline items with optional title", () => {
    const src = [
      "title: Q4 Roadmap",
      "- 2026-11-01 | Kickoff | Aligned on goals with [[Projects/Alpha]]",
      "- 2026-11-15: Beta Release",
      "2026-12-01 | GA Launch | Shipped to all users",
    ].join("\n");

    expect(parseTimelineBlock(src)).toEqual({
      title: "Q4 Roadmap",
      orientation: "vertical",
      items: [
        {
          date: "2026-11-01",
          title: "Kickoff",
          details: "Aligned on goals with [[Projects/Alpha]]",
          children: [],
        },
        {
          date: "2026-11-15",
          title: "Beta Release",
          details: "",
          children: [],
        },
        {
          date: "2026-12-01",
          title: "GA Launch",
          details: "Shipped to all users",
          children: [],
        },
      ],
    });
  });

  it("parses heading-based timeline sections with multi-line details", () => {
    const src = [
      "### 2026-10-01 — Discovery",
      "Interviewed 5 customers.",
      "- Collected pain points",
      "### 2026-10-15: Prototype",
      "Built initial UI.",
    ].join("\n");

    expect(parseTimelineBlock(src)).toEqual({
      title: "",
      orientation: "vertical",
      items: [
        {
          date: "2026-10-01",
          title: "Discovery",
          details: "Interviewed 5 customers.\n- Collected pain points",
          children: [],
        },
        {
          date: "2026-10-15",
          title: "Prototype",
          details: "Built initial UI.",
          children: [],
        },
      ],
    });
  });

  it("parses orientation: horizontal and indented sub-milestones", () => {
    const src = [
      "title: Release Plan",
      "orientation: horizontal",
      "- 2026-11-01 | Phase 1 | Core build",
      "  - 2026-11-05 | Sub-milestone A | Schema",
      "  - 2026-11-10: Sub-milestone B",
      "- 2026-12-01 | Phase 2",
    ].join("\n");

    expect(parseTimelineBlock(src)).toEqual({
      title: "Release Plan",
      orientation: "horizontal",
      items: [
        {
          date: "2026-11-01",
          title: "Phase 1",
          details: "Core build",
          children: [
            { date: "2026-11-05", title: "Sub-milestone A", details: "Schema", children: [] },
            { date: "2026-11-10", title: "Sub-milestone B", details: "", children: [] },
          ],
        },
        {
          date: "2026-12-01",
          title: "Phase 2",
          details: "",
          children: [],
        },
      ],
    });
  });
});
