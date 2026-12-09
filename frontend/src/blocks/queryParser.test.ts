import { describe, expect, it } from "vitest";
import { parseQueryBlockSpec } from "./queryParser";

describe("parseQueryBlockSpec", () => {
  it("defaults to todos/open for tasks language and all/all for query language", () => {
    expect(parseQueryBlockSpec("", "tasks")).toEqual({
      from: "todos",
      status: "open",
      limit: 25,
    });
    expect(parseQueryBlockSpec("", "query")).toEqual({
      from: "all",
      status: "all",
      limit: 25,
    });
  });

  it("parses key-value filters and ignores comments", () => {
    const spec = parseQueryBlockSpec(
      [
        "# Open Security Tasks",
        "from: todos",
        "status: open",
        "category: Security",
        "priority: High",
        "folder: Projects/",
        "search: auth",
        "limit: 10",
        "title: Security Action Items",
      ].join("\n"),
      "query",
    );

    expect(spec).toEqual({
      from: "todos",
      status: "open",
      category: "Security",
      priority: "High",
      folder: "Projects/",
      search: "auth",
      limit: 10,
      title: "Security Action Items",
    });
  });

  it("supports from: all", () => {
    expect(parseQueryBlockSpec("from: all", "query")).toEqual({
      from: "all",
      status: "all",
      limit: 25,
    });
  });
});
