import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AIAssistantPanel } from "./AIAssistantPanel";

describe("AIAssistantPanel", () => {
  it("rewrites selected text, renders inline diff preview, and supports Accept and Discard", async () => {
    const onRewrite = vi.fn().mockResolvedValue({
      original: "Old draft sentence.",
      rewritten: "Concise final sentence.",
      diffLines: [
        { kind: "del", text: "Old draft sentence." },
        { kind: "add", text: "Concise final sentence." },
      ],
    });
    const onApplyRewrite = vi.fn();

    render(
      <AIAssistantPanel
        selectedText="Old draft sentence."
        activeNotePath="notes/spec.md"
        onRewrite={onRewrite}
        onApplyRewrite={onApplyRewrite}
        onSummarize={vi.fn()}
        onResearch={vi.fn()}
      />,
    );

    expect(screen.getByText("notes/spec.md")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText(/Instruction/i), {
      target: { value: "Make concise" },
    });
    fireEvent.click(screen.getByRole("button", { name: /^Rewrite$/i }));

    await waitFor(() => {
      expect(onRewrite).toHaveBeenCalledWith("Old draft sentence.", "Make concise");
    });

    expect(screen.getByText(/-\s*Old draft sentence\./)).toBeInTheDocument();
    expect(screen.getByText(/\+\s*Concise final sentence\./)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Discard/i }));
    expect(screen.queryByRole("button", { name: /Accept/i })).not.toBeInTheDocument();
    expect(onApplyRewrite).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: /^Rewrite$/i }));
    await waitFor(() => {
      expect(screen.getByRole("button", { name: /Accept/i })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole("button", { name: /Accept/i }));
    expect(onApplyRewrite).toHaveBeenCalledWith("Concise final sentence.");
  });

  it("switches to Summarize mode and renders summary and suggested todos", async () => {
    const onSummarize = vi.fn().mockResolvedValue({
      summary: "Discussed Phase 6 audio and AI integration.",
      suggestedTodos: ["Add unit tests", "Wire Wails bindings"],
    });

    render(
      <AIAssistantPanel
        selectedText="Long meeting notes..."
        onRewrite={vi.fn()}
        onSummarize={onSummarize}
        onResearch={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole("tab", { name: /Summarize/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Summarize$/i }));

    await waitFor(() => {
      expect(onSummarize).toHaveBeenCalledWith("Long meeting notes...", true);
    });

    expect(screen.getByText("Discussed Phase 6 audio and AI integration.")).toBeInTheDocument();
    expect(screen.getByText("Add unit tests")).toBeInTheDocument();
    expect(screen.getByText("Wire Wails bindings")).toBeInTheDocument();
  });

  it("switches to Research mode, synthesizes note, and opens created note", async () => {
    const onResearch = vi.fn().mockResolvedValue({
      notePath: "notes/local-stt.md",
      content: "# Local STT\nComparison of whisper.cpp models.",
    });
    const onOpenNote = vi.fn();

    render(
      <AIAssistantPanel
        onRewrite={vi.fn()}
        onSummarize={vi.fn()}
        onResearch={onResearch}
        onOpenNote={onOpenNote}
      />,
    );

    fireEvent.click(screen.getByRole("tab", { name: /Research/i }));
    fireEvent.change(screen.getByLabelText(/Research Prompt/i), {
      target: { value: "Compare local STT models" },
    });
    fireEvent.change(screen.getByLabelText(/Target Note Path/i), {
      target: { value: "notes/local-stt.md" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Synthesize Note/i }));

    await waitFor(() => {
      expect(onResearch).toHaveBeenCalledWith("Compare local STT models", "notes/local-stt.md");
    });

    expect(screen.getByText("notes/local-stt.md")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Open Note/i }));
    expect(onOpenNote).toHaveBeenCalledWith("notes/local-stt.md");
  });

  it("disables buttons while busy and displays role=alert on error", async () => {
    let rejectRewrite!: (err: Error) => void;
    const onRewrite = vi.fn(
      () =>
        new Promise<{
          original: string;
          rewritten: string;
          diffLines: { kind: "same" | "add" | "del"; text: string }[];
        }>((_resolve, reject) => {
          rejectRewrite = reject;
        }),
    );

    render(
      <AIAssistantPanel
        selectedText="Draft"
        onRewrite={onRewrite}
        onSummarize={vi.fn()}
        onResearch={vi.fn()}
      />,
    );

    const rewriteBtn = screen.getByRole("button", { name: /^Rewrite$/i });
    fireEvent.click(rewriteBtn);
    expect(rewriteBtn).toBeDisabled();

    rejectRewrite(new Error("AI provider unavailable"));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("AI provider unavailable");
    });
    expect(rewriteBtn).not.toBeDisabled();
  });

  it("syncs updated selectedText, handles unchecking todo extraction, and clears errors on mode switch", async () => {
    const onSummarize = vi.fn().mockRejectedValueOnce(new Error("Summarize failed")).mockResolvedValueOnce({
      summary: "Short summary",
      suggestedTodos: [],
    });

    const { rerender } = render(
      <AIAssistantPanel
        selectedText="First note"
        onRewrite={vi.fn()}
        onSummarize={onSummarize}
        onResearch={vi.fn()}
      />,
    );

    rerender(
      <AIAssistantPanel
        selectedText="Second note"
        onRewrite={vi.fn()}
        onSummarize={onSummarize}
        onResearch={vi.fn()}
      />,
    );

    expect(screen.getByLabelText(/Source Text/i)).toHaveValue("Second note");

    fireEvent.click(screen.getByRole("tab", { name: /Summarize/i }));
    const checkbox = screen.getByRole("checkbox", { name: /Extract suggested todos/i });
    fireEvent.click(checkbox);
    expect(checkbox).not.toBeChecked();

    fireEvent.click(screen.getByRole("button", { name: /^Summarize$/i }));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("Summarize failed");
    });

    // Switching mode clears the prior error alert.
    fireEvent.click(screen.getByRole("tab", { name: /Research/i }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: /Summarize/i }));
    fireEvent.click(screen.getByRole("button", { name: /^Summarize$/i }));
    await waitFor(() => {
      expect(onSummarize).toHaveBeenLastCalledWith("Second note", false);
    });
  });
});
