import { describe, expect, it } from "vitest";
import {
  extractTranscriptSpeakers,
  parseEventAudioPaths,
  renameTranscriptSpeaker,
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
});
