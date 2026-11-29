import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { DocumentLinkChip } from "./DocumentLinkChip";

afterEach(cleanup);

describe("DocumentLinkChip", () => {
  it("renders file-type icon and filename", () => {
    render(<DocumentLinkChip relPath="assets/pdfs/Spec.pdf" onOpenInNewTab={vi.fn()} onOpenInExternalApp={vi.fn()} />);
    expect(screen.getByText("Spec.pdf")).toBeInTheDocument();
    expect(screen.getByTestId("document-chip-icon")).toHaveAttribute("data-kind", "pdf");
  });
  it("primary click opens in a new tab with the relPath", () => {
    const onTab = vi.fn();
    const onExt = vi.fn();
    render(<DocumentLinkChip relPath="assets/pdfs/Spec.pdf" onOpenInNewTab={onTab} onOpenInExternalApp={onExt} />);
    fireEvent.click(screen.getByRole("button", { name: /open Spec\.pdf in new tab/i }));
    expect(onTab).toHaveBeenCalledWith("assets/pdfs/Spec.pdf");
    expect(onExt).not.toHaveBeenCalled();
  });
  it("secondary button opens in the external app", () => {
    const onTab = vi.fn();
    const onExt = vi.fn();
    render(<DocumentLinkChip relPath="assets/word/Doc.docx" onOpenInNewTab={onTab} onOpenInExternalApp={onExt} />);
    fireEvent.click(screen.getByRole("button", { name: /open Doc\.docx in external app/i }));
    expect(onExt).toHaveBeenCalledWith("assets/word/Doc.docx");
    expect(onTab).not.toHaveBeenCalled();
  });
});
