import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { EmbeddedMarkdownBlock } from "./index";

afterEach(() => {
  cleanup();
});

describe("EmbeddedMarkdownBlock — Framed Callout Card, Rich Inline Syntax & Rendered/Raw Toggle", () => {
  const sampleNestedMarkdown = [
    "# Q4 Architecture Excerpt",
    "",
    "Key points for `MindFS` and [[Projects/Project-Alpha|Project Alpha]]:",
    "",
    "- =={green}Approved atomic write-sync-rename== protocol",
    "- ==Default yellow highlight== for compatibility",
    "- Review [Go CDK Docs](https://gocloud.dev/howto/blob/) before sprint",
  ].join("\n");

  it("renders headings, lists, code spans, colored highlights, and links inside a framed callout card", () => {
    const onOpenExternalUrl = vi.fn();
    const onOpenWikiLink = vi.fn();

    render(
      <EmbeddedMarkdownBlock
        language="markdown"
        code={sampleNestedMarkdown}
        onOpenExternalUrl={onOpenExternalUrl}
        onOpenWikiLink={onOpenWikiLink}
      />,
    );

    const card = screen.getByTestId("embedded-markdown-card");
    expect(card).toBeInTheDocument();

    expect(
      screen.getByRole("heading", { level: 1, name: "Q4 Architecture Excerpt" }),
    ).toBeInTheDocument();
    expect(screen.getByText("MindFS").tagName).toBe("CODE");

    // Colored highlights
    const greenHighlight = screen.getByText("Approved atomic write-sync-rename");
    expect(greenHighlight.tagName).toBe("MARK");
    expect(greenHighlight).toHaveAttribute("data-highlight-color", "green");

    const yellowHighlight = screen.getByText("Default yellow highlight");
    expect(yellowHighlight.tagName).toBe("MARK");
    expect(yellowHighlight).toHaveAttribute("data-highlight-color", "yellow");

    // External link invokes onOpenExternalUrl safely
    const extLink = screen.getByRole("link", { name: /Go CDK Docs/i });
    expect(extLink).toHaveAttribute("href", "https://gocloud.dev/howto/blob/");
    fireEvent.click(extLink);
    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://gocloud.dev/howto/blob/");

    // WikiLink invokes onOpenWikiLink
    const wikiLink = screen.getByRole("button", { name: "Project Alpha" });
    fireEvent.click(wikiLink);
    expect(onOpenWikiLink).toHaveBeenCalledWith("Projects/Project-Alpha");
  });

  it("toggles cleanly between Rendered view and Raw Source view", () => {
    render(
      <EmbeddedMarkdownBlock
        language="md"
        code={"## Quoted Heading\n\n- =={red}Blocker item=="}
      />,
    );

    expect(
      screen.getByRole("heading", { level: 2, name: "Quoted Heading" }),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("embedded-markdown-raw")).not.toBeInTheDocument();

    // Switch to Raw Source
    fireEvent.click(screen.getByRole("button", { name: /Raw Source/i }));
    const rawPre = screen.getByTestId("embedded-markdown-raw");
    expect(rawPre).toHaveTextContent("## Quoted Heading");
    expect(rawPre).toHaveTextContent("=={red}Blocker item==");

    // Switch back to Rendered
    fireEvent.click(screen.getByRole("button", { name: /Rendered/i }));
    expect(
      screen.getByRole("heading", { level: 2, name: "Quoted Heading" }),
    ).toBeInTheDocument();
  });
});
