import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { JsonBlock } from "./index";

afterEach(() => {
  cleanup();
});

describe("JsonBlock — Validation Badge, Line/Offset Diagnostics, Collapsible Tree & Formatted View", () => {
  const validJson = JSON.stringify({
    mindId: "mind_work_01",
    encrypted: true,
    retentionDays: 30,
    categories: ["Security", "Engineering"],
    sync: {
      provider: "s3",
      bucket: "braindump-work",
    },
  });

  it("displays Valid JSON badge, collapsible key/value tree, formatted pretty-printed view, and copies formatted JSON", () => {
    const onCopy = vi.fn();
    render(<JsonBlock language="json" code={validJson} onCopy={onCopy} />);

    const badge = screen.getByTestId("json-status-badge");
    expect(badge).toHaveTextContent("Valid JSON");

    // Collapsible tree view renders keys & values
    const treeView = screen.getByTestId("json-tree-view");
    expect(treeView).toHaveTextContent("mindId");
    expect(treeView).toHaveTextContent('"mind_work_01"');
    expect(treeView).toHaveTextContent("sync");
    expect(treeView).toHaveTextContent('"braindump-work"');

    // Formatted pretty-printed view is rendered alongside tree view
    const prettyView = screen.getByTestId("json-pretty-view");
    expect(prettyView.textContent).toContain('  "mindId": "mind_work_01"');
    expect(prettyView.textContent).toContain('    "provider": "s3"');

    // Collapsing nested object node "sync" hides its children until re-expanded
    const syncToggle = screen.getByRole("button", { name: /Toggle sync/i });
    expect(syncToggle).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(syncToggle);
    expect(syncToggle).toHaveAttribute("aria-expanded", "false");
    expect(treeView).not.toHaveTextContent('"braindump-work"');

    fireEvent.click(syncToggle);
    expect(syncToggle).toHaveAttribute("aria-expanded", "true");
    expect(treeView).toHaveTextContent('"braindump-work"');

    // Copy button copies pretty-printed JSON
    fireEvent.click(screen.getByRole("button", { name: /Copy JSON/i }));
    expect(onCopy).toHaveBeenCalledWith(
      JSON.stringify(JSON.parse(validJson), null, 2),
    );
  });

  it("displays exact line and offset error badge when JSON is malformed", () => {
    const malformedJson = [
      "{",
      '  "mindId": "work",',
      '  "broken": [1, 2, ]',
      "}",
    ].join("\n");

    render(<JsonBlock language="json" code={malformedJson} />);

    const badge = screen.getByTestId("json-status-badge");
    expect(badge).toHaveTextContent(/Invalid JSON/i);
    expect(badge).toHaveTextContent(/Line 3/i);
    expect(badge).toHaveTextContent(/Offset/i);

    const errorAlert = screen.getByTestId("json-error-details");
    expect(errorAlert).toHaveAttribute("role", "alert");
    expect(errorAlert).toHaveTextContent(/Line 3/i);
  });

  it("supports comments and trailing commas when language is jsonc", () => {
    const jsoncCode = [
      "{",
      "  // Mind configuration comment",
      '  "mindName": "Personal Mind",',
      "  /* Multi-line comment */",
      '  "e2ee": true,',
      "}",
    ].join("\n");

    render(<JsonBlock language="jsonc" code={jsoncCode} />);
    expect(screen.getByTestId("json-status-badge")).toHaveTextContent(/Valid JSON/i);
    expect(screen.getByTestId("json-tree-view")).toHaveTextContent('"Personal Mind"');
  });

  it("auto-expands only the first two levels so deep documents do not mount every node", () => {
    const deep = JSON.stringify({ a: { b: { c: { d: "deepest" } } } });
    render(<JsonBlock language="json" code={deep} />);
    const tree = screen.getByTestId("json-tree-view");
    expect(screen.getByRole("button", { name: /Toggle a$/ })).toHaveAttribute("aria-expanded", "true");
    const b = screen.getByRole("button", { name: /Toggle b$/ });
    expect(b).toHaveAttribute("aria-expanded", "false");
    expect(tree).not.toHaveTextContent("deepest");
    fireEvent.click(b);
    fireEvent.click(screen.getByRole("button", { name: /Toggle c$/ }));
    expect(tree).toHaveTextContent("deepest");
  });
});
