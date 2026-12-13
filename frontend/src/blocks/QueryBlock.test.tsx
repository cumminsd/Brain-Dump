import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { QueryBlock, type QueryDataProvider } from "./QueryBlock";

describe("QueryBlock", () => {
  it("queries and filters todos, supports toggling checkboxes and opening sources", async () => {
    const toggleTodo = vi.fn().mockResolvedValue(undefined);
    const openUri = vi.fn();
    const provider: QueryDataProvider = {
      listTodos: vi.fn().mockResolvedValue([
        {
          id: "t-1",
          text: "Rotate API keys",
          completed: false,
          category: "Security",
          priority: "High",
          due: "2026-12-10",
          sourcePath: "Projects/Auth.md",
          sourceLabel: "Auth",
        },
        {
          id: "t-2",
          text: "Buy coffee",
          completed: false,
          category: "Personal",
          sourcePath: "Notes/Home.md",
          sourceLabel: "Home",
        },
      ]),
      toggleTodo,
      openUri,
    };

    render(
      <QueryBlock
        code={"status: open\ncategory: Security\ntitle: Security Todos"}
        language="tasks"
        provider={provider}
      />,
    );

    await waitFor(() => expect(screen.getByText("Rotate API keys")).toBeInTheDocument());
    expect(screen.queryByText("Buy coffee")).toBeNull();
    expect(screen.getByText("Security Todos")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: /Rotate API keys/i }));
    await waitFor(() => expect(toggleTodo).toHaveBeenCalledWith("t-1", true));

    fireEvent.click(screen.getByRole("button", { name: "Auth" }));
    expect(openUri).toHaveBeenCalledWith("Projects/Auth.md", "Auth");
  });

  it("queries notes by folder or search text and opens note on click", async () => {
    const openUri = vi.fn();
    const provider: QueryDataProvider = {
      listFiles: vi.fn().mockResolvedValue([
        { path: "Projects/Alpha.md", name: "Alpha.md", title: "Alpha", isDir: false },
        { path: "People/Alice.md", name: "Alice.md", title: "Alice", isDir: false },
      ]),
      openUri,
    };

    render(<QueryBlock code={"from: notes\nfolder: Projects/"} language="query" provider={provider} />);

    await waitFor(() => expect(screen.getByRole("button", { name: "Alpha" })).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "Alice" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Alpha" }));
    expect(openUri).toHaveBeenCalledWith("Projects/Alpha.md", "Alpha");
  });

  it("excludes semantic-only hits and deduplicates paths when search is specified", async () => {
    const provider: QueryDataProvider = {
      searchNotes: vi.fn().mockResolvedValue([
        { path: "Notes/Match.md", title: "Match", matchType: "exact" },
        { path: "Notes/Match.md", title: "Match", matchType: "exact" },
        { path: "Notes/Lexical.md", title: "Lexical", matchType: "lexical" },
        { path: "Notes/Unrelated.md", title: "Unrelated", matchType: "semantic" },
      ]),
    };

    render(<QueryBlock code={"from: notes\nsearch: needle"} language="query" provider={provider} />);

    await waitFor(() => expect(screen.getByRole("button", { name: "Match" })).toBeInTheDocument());
    expect(screen.getAllByRole("button", { name: "Match" })).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Lexical" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unrelated" })).toBeNull();
  });

  it("includes notes linked from matching events when searching with from: all without listing events", async () => {
    const provider: QueryDataProvider = {
      searchNotes: vi.fn().mockResolvedValue([
        { path: "events/2026-12-01T10-00-00.md", title: "1:1 with Jarad", matchType: "exact" },
      ]),
      readNote: vi.fn().mockResolvedValue({
        content: "---\ntitle: 1:1 with Jarad\n---\nDiscussed [[People/Jarad Duersch]] and needle.",
      }),
      listFiles: vi.fn().mockResolvedValue([
        { path: "People/Jarad Duersch.md", name: "Jarad Duersch.md", title: "Jarad Duersch", isDir: false },
      ]),
    };

    const { rerender } = render(
      <QueryBlock code={"from: notes\nsearch: needle"} language="query" provider={provider} />,
    );
    await waitFor(() => expect(screen.getByText(/No matching notes/i)).toBeInTheDocument());

    rerender(<QueryBlock code={"from: all\nsearch: needle"} language="query" provider={provider} />);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Jarad Duersch" })).toBeInTheDocument(),
    );
    expect(screen.queryByRole("button", { name: "1:1 with Jarad" })).toBeNull();
  });

  it("renders inline alert and reverts checkbox when toggleTodo rejects", async () => {
    const provider: QueryDataProvider = {
      listTodos: vi.fn().mockResolvedValue([
        { id: "todo-1", text: "Ship release", completed: false, sourcePath: "notes/A.md" },
      ]),
      toggleTodo: vi.fn().mockRejectedValue(new Error("disk read-only")),
    };

    render(<QueryBlock code={"from: todos"} language="query" provider={provider} />);
    const checkbox = (await screen.findByRole("checkbox")) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);

    fireEvent.click(checkbox);
    expect(await screen.findByRole("alert")).toHaveTextContent("disk read-only");
    expect(checkbox.checked).toBe(false);
  });
});
