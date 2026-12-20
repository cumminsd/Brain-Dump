import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { QueryBlock, type QueryDataProvider } from "./QueryBlock";

describe("QueryBlock", () => {
  it("renders todo results from Go executeQuery, supports toggling and opening sources", async () => {
    const toggleTodo = vi.fn().mockResolvedValue(undefined);
    const openUri = vi.fn();
    const provider: QueryDataProvider = {
      executeQuery: vi.fn().mockResolvedValue({
        spec: { from: "todos", status: "open", limit: 25, title: "Security Todos" },
        todos: [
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
        ],
        notes: [],
      }),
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
    expect(screen.getByText("Security Todos")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: /Rotate API keys/i }));
    await waitFor(() => expect(toggleTodo).toHaveBeenCalledWith("t-1", true));

    fireEvent.click(screen.getByRole("button", { name: "Auth" }));
    expect(openUri).toHaveBeenCalledWith("Projects/Auth.md", "Auth");
  });

  it("renders note results from executeQuery and opens note on click", async () => {
    const openUri = vi.fn();
    const provider: QueryDataProvider = {
      executeQuery: vi.fn().mockResolvedValue({
        spec: { from: "notes", status: "all", limit: 25, folder: "Projects/" },
        todos: [],
        notes: [{ path: "Projects/Alpha.md", title: "Alpha" }],
      }),
      openUri,
    };

    render(<QueryBlock code={"from: notes\nfolder: Projects/"} language="query" provider={provider} />);

    await waitFor(() => expect(screen.getByRole("button", { name: "Alpha" })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Alpha" }));
    expect(openUri).toHaveBeenCalledWith("Projects/Alpha.md", "Alpha");
  });

  it("refreshes when subscribeRefresh fires", async () => {
    let listener: (() => void) | undefined;
    const executeQuery = vi
      .fn()
      .mockResolvedValueOnce({
        spec: { from: "notes", status: "all", limit: 25 },
        todos: [],
        notes: [{ path: "Notes/First.md", title: "First" }],
      })
      .mockResolvedValueOnce({
        spec: { from: "notes", status: "all", limit: 25 },
        todos: [],
        notes: [{ path: "Notes/Second.md", title: "Second" }],
      });

    const provider: QueryDataProvider = {
      executeQuery,
      subscribeRefresh: (cb) => {
        listener = cb;
        return () => {
          listener = undefined;
        };
      },
    };

    render(<QueryBlock code={"from: notes"} language="query" provider={provider} />);
    await waitFor(() => expect(screen.getByRole("button", { name: "First" })).toBeInTheDocument());

    act(() => {
      listener?.();
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Second" })).toBeInTheDocument());
    expect(executeQuery).toHaveBeenCalledTimes(2);
  });

  it("renders inline alert and reverts checkbox when toggleTodo rejects", async () => {
    const provider: QueryDataProvider = {
      executeQuery: vi.fn().mockResolvedValue({
        spec: { from: "todos", status: "open", limit: 25 },
        todos: [
          {
            id: "todo-1",
            text: "Ship release",
            completed: false,
            sourcePath: "notes/A.md",
            sourceLabel: "A",
          },
        ],
        notes: [],
      }),
      toggleTodo: vi.fn().mockRejectedValue(new Error("disk read-only")),
    };

    render(<QueryBlock code={"from: todos"} language="query" provider={provider} />);
    const checkbox = (await screen.findByRole("checkbox")) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);

    fireEvent.click(checkbox);
    expect(await screen.findByRole("alert")).toHaveTextContent("disk read-only");
    expect(checkbox.checked).toBe(false);
  });

  it("renders disconnected error, query rejection error, and empty states", async () => {
    const { rerender } = render(<QueryBlock code={"from: notes"} language="query" />);
    expect(screen.getByText("Live query provider is not connected.")).toBeInTheDocument();

    rerender(
      <QueryBlock
        code={"from: notes"}
        language="query"
        provider={{ executeQuery: vi.fn().mockRejectedValue(new Error("sqlite busy")) }}
      />,
    );
    await waitFor(() => expect(screen.getByText("sqlite busy")).toBeInTheDocument());

    rerender(
      <QueryBlock
        code={"from: events"}
        language="query"
        provider={{
          executeQuery: vi.fn().mockResolvedValue({
            spec: { from: "events", status: "all", limit: 25 },
            todos: [],
            notes: [],
          }),
        }}
      />,
    );
    await waitFor(() => expect(screen.getByText("No matching events.")).toBeInTheDocument());
  });

  it("ignores stale async query responses and stops propagation on interactive controls", async () => {
    let resolveFirst!: (val: {
      spec: { from: "notes"; status: "all"; limit: 25 };
      todos: [];
      notes: Array<{ path: string; title: string }>;
    }) => void;
    let resolveSecond!: (val: {
      spec: { from: "notes"; status: "all"; limit: 25 };
      todos: [];
      notes: Array<{ path: string; title: string }>;
    }) => void;

    const executeQuery = vi
      .fn()
      .mockImplementationOnce(() => new Promise((r) => { resolveFirst = r; }))
      .mockImplementationOnce(() => new Promise((r) => { resolveSecond = r; }));

    const onEditSource = vi.fn();
    const openUri = vi.fn();
    const provider: QueryDataProvider = { executeQuery, openUri };

    const { rerender } = render(
      <QueryBlock code={"from: notes\nsearch: old"} language="query" provider={provider} onEditSource={onEditSource} />,
    );
    rerender(
      <QueryBlock code={"from: notes\nsearch: new"} language="query" provider={provider} onEditSource={onEditSource} />,
    );

    resolveSecond({
      spec: { from: "notes", status: "all", limit: 25 },
      todos: [],
      notes: [{ path: "Notes/Fresh.md", title: "Fresh" }],
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Fresh" })).toBeInTheDocument());

    // Resolving the earlier stale promise must not overwrite "Fresh".
    resolveFirst({
      spec: { from: "notes", status: "all", limit: 25 },
      todos: [],
      notes: [{ path: "Notes/Stale.md", title: "Stale" }],
    });
    await waitFor(() => expect(screen.getByRole("button", { name: "Fresh" })).toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "Stale" })).toBeNull();

    // Clicking note link must not trigger onEditSource.
    fireEvent.click(screen.getByRole("button", { name: "Fresh" }));
    expect(openUri).toHaveBeenCalledWith("Notes/Fresh.md", "Fresh");
    expect(onEditSource).not.toHaveBeenCalled();

    // Clicking container triggers onEditSource.
    fireEvent.click(screen.getByTestId("query-block"));
    expect(onEditSource).toHaveBeenCalledTimes(1);
  });
});
