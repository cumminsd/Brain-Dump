import { describe, expect, it } from "vitest";
import {
  extractEventTranscript,
  extractTranscriptSpeakers,
  parseEventAudioPaths,
  renameTranscriptSpeaker,
  upsertEventSummary,
} from "./eventRecordings";

describe("parseEventAudioPaths", () => {
  it("parses scalar audio frontmatter", () => {
    const md = '---\ntype: event\naudio: "[[assets/audio/2026-12-11T10-00-00.wav]]"\n---\n\nBody';
    expect(parseEventAudioPaths(md)).toEqual([
      "assets/audio/2026-12-11T10-00-00.wav",
    ]);
  });

  it("parses multi-item YAML audio list", () => {
    const md = [
      "---",
      "type: event",
      "audio:",
      '  - "[[assets/audio/rec1.wav]]"',
      '  - "[[assets/audio/rec2.wav]]"',
      "---",
      "Body",
    ].join("\n");
    expect(parseEventAudioPaths(md)).toEqual([
      "assets/audio/rec1.wav",
      "assets/audio/rec2.wav",
    ]);
  });
});

describe("transcript speaker helpers", () => {
  const md = [
    "---",
    "type: event",
    "---",
    "",
    "## Transcript",
    "",
    "- **[00:00] Speaker 1:** Welcome everyone",
    "- **[00:05] Me:** Thanks!",
    "- **[00:10] Speaker 1:** Let's begin.",
  ].join("\n");

  it("extracts unique speakers in order of appearance", () => {
    expect(extractTranscriptSpeakers(md)).toEqual(["Speaker 1", "Me"]);
  });

  it("renames a speaker label across all transcript lines", () => {
    const updated = renameTranscriptSpeaker(md, "Speaker 1", "Alice");
    expect(updated).toContain("- **[00:00] Alice:** Welcome everyone");
    expect(updated).toContain("- **[00:10] Alice:** Let's begin.");
    expect(updated).toContain("- **[00:05] Me:** Thanks!");
  });

  it("extracts transcript body even when audio frontmatter has been deleted", () => {
    const extracted = extractEventTranscript(
      md + "\n\n## Follow-up\n\nNext steps here.",
    );
    expect(extracted).toBe(
      [
        "- **[00:00] Speaker 1:** Welcome everyone",
        "- **[00:05] Me:** Thanks!",
        "- **[00:10] Speaker 1:** Let's begin.",
      ].join("\n"),
    );
  });

  it("inserts ## Summary before ## Transcript and updates existing ## Summary in place", () => {
    const withSummary = upsertEventSummary(md, "- Discussed kickoff.\n- [ ] Send notes");
    const summaryIdx = withSummary.indexOf("## Summary");
    const transcriptIdx = withSummary.indexOf("## Transcript");
    expect(summaryIdx).toBeGreaterThan(-1);
    expect(transcriptIdx).toBeGreaterThan(summaryIdx);
    expect(withSummary).toContain("- Discussed kickoff.");
    expect(withSummary).toContain("- [ ] Send notes");

    const updated = upsertEventSummary(withSummary, "- Updated summary bullet.");
    expect(updated.match(/^## Summary$/gm)).toHaveLength(1);
    expect(updated).toContain("- Updated summary bullet.");
    expect(updated).not.toContain("- Discussed kickoff.");
    expect(updated).toContain("## Transcript");
  });
});
