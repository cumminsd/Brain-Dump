import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderMiniMarkdown } from "./miniMarkdown";

describe("renderMiniMarkdown", () => {
  it("renders headings, lists, fenced code, paragraphs, and inline formatting", () => {
    const src = [
      "## Section",
      "",
      "Text with `code`, **bold**, ==plain==, =={green}colored==.",
      "",
      "- Bullet one",
      "- Bullet two",
      "",
      "1. First",
      "2. Second",
      "",
      "```",
      "const x = 1;",
      "```",
    ].join("\n");

    const { container } = render(<div>{renderMiniMarkdown(src, {})}</div>);

    expect(container.querySelector("h2")?.textContent).toBe("Section");
    expect(container.querySelector("code")?.textContent).toBe("code");
    expect(container.querySelector("strong")?.textContent).toBe("bold");
    const marks = container.querySelectorAll("mark");
    expect(marks).toHaveLength(2);
    expect(marks[0].getAttribute("data-highlight-color")).toBe("yellow");
    expect(marks[1].getAttribute("data-highlight-color")).toBe("green");
    expect(container.querySelectorAll("ul li")).toHaveLength(2);
    expect(container.querySelectorAll("ol li")).toHaveLength(2);
    expect(container.querySelector("pre.bd-code code")?.textContent).toBe("const x = 1;");
  });

  it("handles wikilinks and external links safely", () => {
    const onOpenWikiLink = vi.fn();
    const onOpenExternalUrl = vi.fn();
    const src = [
      "See [[Target Note|Alias]] and [[Plain Link]].",
      "Visit [Docs](https://example.com) or [Bad](javascript:alert(1)).",
    ].join("\n");

    const { container } = render(
      <div>{renderMiniMarkdown(src, { onOpenWikiLink, onOpenExternalUrl })}</div>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Alias" }));
    expect(onOpenWikiLink).toHaveBeenCalledWith("Target Note");

    fireEvent.click(screen.getByRole("button", { name: "Plain Link" }));
    expect(onOpenWikiLink).toHaveBeenCalledWith("Plain Link");

    const safeLink = screen.getByRole("link", { name: "Docs" });
    fireEvent.click(safeLink);
    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://example.com");

    // Unsafe javascript: link renders as inert <span>, not <a>
    expect(screen.queryByRole("link", { name: "Bad" })).toBeNull();
    expect(container.textContent).toContain("Bad");
  });
});
