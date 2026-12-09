import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { CalloutBlock } from "./CalloutBlock";

describe("CalloutBlock", () => {
  it("parses type/title headers, renders mini-markdown body, and edits on click", () => {
    const onEditSource = vi.fn();
    const onOpenWikiLink = vi.fn();
    const code = [
      "type: warning",
      "title: Check Backup",
      "Always verify **snapshots** in [[Projects/Sync]] before migrating.",
    ].join("\n");

    render(
      <CalloutBlock
        code={code}
        language="callout"
        onEditSource={onEditSource}
        onOpenWikiLink={onOpenWikiLink}
      />,
    );

    const block = screen.getByTestId("callout-block");
    expect(block).toHaveAttribute("data-callout-type", "warning");
    expect(screen.getByText("Check Backup")).toBeInTheDocument();
    expect(screen.getByText("snapshots").tagName).toBe("STRONG");

    fireEvent.click(screen.getByRole("button", { name: "Projects/Sync" }));
    expect(onOpenWikiLink).toHaveBeenCalledWith("Projects/Sync");
    expect(onEditSource).not.toHaveBeenCalled();

    fireEvent.click(block);
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });

  it("supports [!type] Title syntax and defaults to note", () => {
    const { rerender } = render(
      <CalloutBlock code={"[!tip] Shortcut\nPress Ctrl+K."} language="admonition" />,
    );
    expect(screen.getByTestId("callout-block")).toHaveAttribute("data-callout-type", "tip");
    expect(screen.getByText("Shortcut")).toBeInTheDocument();
    expect(screen.getByText("Press Ctrl+K.")).toBeInTheDocument();

    rerender(<CalloutBlock code="Plain callout body" language="callout" />);
    expect(screen.getByTestId("callout-block")).toHaveAttribute("data-callout-type", "note");
    expect(screen.getByText("Note")).toBeInTheDocument();
  });

  it("renders task checkboxes, italic, strikethrough, and blockquotes inside callouts", () => {
    const code = [
      "type: info",
      "title: Details",
      "- [ ] Open item with *emphasis*",
      "- [x] Done ~~old~~ item",
      "> Quoted note",
    ].join("\n");

    render(<CalloutBlock code={code} language="callout" />);

    const checkboxes = screen.getAllByRole("checkbox") as HTMLInputElement[];
    expect(checkboxes).toHaveLength(2);
    expect(checkboxes[0].checked).toBe(false);
    expect(checkboxes[1].checked).toBe(true);
    expect(screen.getByText("emphasis").tagName).toBe("EM");
    expect(screen.getByText("old").tagName).toBe("DEL");
    expect(screen.getByText("Quoted note").closest("blockquote")).not.toBeNull();
  });
});
