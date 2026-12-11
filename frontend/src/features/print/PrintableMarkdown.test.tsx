import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createDefaultCodeBlockRegistry } from "../../blocks/registry";
import { MarkdownPreviewProvider } from "../MarkdownPreviewContext";
import { PrintableMarkdown } from "./PrintableMarkdown";

describe("PrintableMarkdown", () => {
  it("strips frontmatter and managed events footer while rendering headings, lists, tasks, and tables", () => {
    const md = [
      "---",
      "title: Sprint Plan",
      "---",
      "",
      "# Sprint Plan",
      "",
      "Overview with **bold**, *italic*, `code`, ==highlight==, and [[Project-Alpha|Alpha]].",
      "",
      "- [ ] Ship PDF export [category:: Work] [due:: 2026-12-15]",
      "- [x] Remove unused dockview",
      "",
      "| Owner | Status |",
      "| --- | --- |",
      "| Alice | Done |",
      "",
      "<!-- braindump:events:start -->",
      "## Events",
      "- [[events/2026-12-10T09-00|Kickoff]]",
      "<!-- braindump:events:end -->",
    ].join("\n");

    const { container } = render(<PrintableMarkdown markdown={md} />);

    expect(screen.getByRole("heading", { level: 1, name: "Sprint Plan" })).toBeInTheDocument();
    expect(screen.getByText("bold").tagName).toBe("STRONG");
    expect(screen.getByText("italic").tagName).toBe("EM");
    expect(screen.getByText("code").tagName).toBe("CODE");
    expect(screen.getByText("highlight").tagName).toBe("MARK");
    expect(screen.getByText("Alpha")).toBeInTheDocument();

    const checkboxes = screen.getAllByRole("checkbox");
    expect(checkboxes).toHaveLength(2);
    expect(checkboxes[0]).not.toBeChecked();
    expect(checkboxes[1]).toBeChecked();
    expect(screen.getByText("Work")).toBeInTheDocument();
    expect(screen.getByText("2026-12-15")).toBeInTheDocument();

    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("Done")).toBeInTheDocument();

    // Frontmatter and managed events footer must not leak into the body
    expect(container.textContent).not.toContain("title: Sprint Plan");
    expect(container.textContent).not.toContain("Kickoff");
  });

  it("renders fenced code blocks via CodeBlockRegistry and inline LaTeX via KaTeX", () => {
    const registry = createDefaultCodeBlockRegistry();
    const md = [
      "Equation: $E = mc^2$",
      "",
      "```json",
      '{"ok": true}',
      "```",
    ].join("\n");

    const { container } = render(
      <MarkdownPreviewProvider value={{ codeBlockRegistry: registry, themeMode: "light" }}>
        <PrintableMarkdown markdown={md} />
      </MarkdownPreviewProvider>,
    );

    expect(container.querySelector(".katex")).toBeInTheDocument();
    expect(screen.getByTestId("json-block")).toBeInTheDocument();
  });

  it("delegates ![[embed]] syntax to renderEmbedWidget when provided", () => {
    const renderEmbedWidget = (embed: { target: string; title?: string }) => {
      const img = document.createElement("img");
      img.alt = embed.title || embed.target;
      img.src = `https://example.local/${embed.target}`;
      return img;
    };

    render(
      <MarkdownPreviewProvider value={{ renderEmbedWidget }}>
        <PrintableMarkdown markdown={"![[assets/images/diagram.png|Architecture]]"} />
      </MarkdownPreviewProvider>,
    );

    const img = screen.getByRole("img", { name: "Architecture" });
    expect(img).toHaveAttribute("src", "https://example.local/assets/images/diagram.png");
  });

  it("preserves single newlines inside paragraphs as line breaks", () => {
    const { container } = render(
      <PrintableMarkdown markdown={"First line\nSecond line\nThird line"} />,
    );

    const p = container.querySelector("p.bd-print-paragraph");
    expect(p).toBeInTheDocument();
    expect(p?.querySelectorAll("br")).toHaveLength(2);
  });
});
