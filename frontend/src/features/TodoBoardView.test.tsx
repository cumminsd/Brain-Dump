import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TodoBoardView } from "./TodoBoardView";
import type { TodoItem } from "./types";

const SAMPLE_TODOS: TodoItem[] = [
  {
    id: "todo-1",
    text: "Finalize AES-256-GCM key derivation spec",
    completed: false,
    category: "Security",
    due: "2026-12-05",
    priority: "High",
    sourcePath: "events/2026-11-28T10-45-00.md",
    sourceLabel: "Event 2026-11-28 10:45",
    sourceType: "event",
    linkedNoteLabel: "[[Project-Alpha]]",
  },
  {
    id: "todo-2",
    text: "Schedule penetration test window",
    completed: false,
    category: "Security",
    due: "2026-12-15",
    sourcePath: "Projects/Project-Alpha.md",
    sourceLabel: "[[Projects/Project-Alpha]]",
    sourceType: "note",
  },
  {
    id: "todo-3",
    text: "Share S3 IAM policy template with Sarah",
    completed: true,
    category: "Engineering",
    due: "2026-11-28",
    sourcePath: "events/2026-11-28T14-30-00.md",
    sourceLabel: "Event 2026-11-28 14:30",
    sourceType: "event",
  },
];

describe("TodoBoardView", () => {
  it("groups todos by category by default and filters open todos", () => {
    render(
      <TodoBoardView
        todos={SAMPLE_TODOS}
        onToggleTodo={vi.fn()}
        onOpenSource={vi.fn()}
      />,
    );

    expect(screen.getByTestId("todo-group-Security")).toBeInTheDocument();
    expect(screen.getByText("Security (2)")).toBeInTheDocument();
    expect(screen.getByText("Finalize AES-256-GCM key derivation spec")).toBeInTheDocument();
    expect(screen.getByText("Schedule penetration test window")).toBeInTheDocument();
    // Completed todo is hidden under default "open" filter
    expect(screen.queryByText("Share S3 IAM policy template with Sarah")).not.toBeInTheDocument();
  });

  it("supports switching filter to completed or all and searching", () => {
    render(
      <TodoBoardView
        todos={SAMPLE_TODOS}
        onToggleTodo={vi.fn()}
        onOpenSource={vi.fn()}
      />,
    );

    const filterSelect = screen.getByLabelText(/Filter todos/i);
    fireEvent.change(filterSelect, { target: { value: "all" } });
    expect(screen.getByText("Share S3 IAM policy template with Sarah")).toBeInTheDocument();

    fireEvent.change(filterSelect, { target: { value: "completed" } });
    expect(screen.getByText("Share S3 IAM policy template with Sarah")).toBeInTheDocument();
    expect(screen.queryByText("Finalize AES-256-GCM key derivation spec")).not.toBeInTheDocument();

    fireEvent.change(filterSelect, { target: { value: "all" } });
    const searchInput = screen.getByPlaceholderText(/Search todos/i);
    fireEvent.change(searchInput, { target: { value: "penetration" } });
    expect(screen.getByText("Schedule penetration test window")).toBeInTheDocument();
    expect(screen.queryByText("Finalize AES-256-GCM key derivation spec")).not.toBeInTheDocument();
  });

  it("supports grouping by due date and source", () => {
    render(
      <TodoBoardView
        todos={SAMPLE_TODOS}
        onToggleTodo={vi.fn()}
        onOpenSource={vi.fn()}
        initialFilter="all"
      />,
    );

    const groupSelect = screen.getByLabelText(/Group todos by/i);
    fireEvent.change(groupSelect, { target: { value: "due" } });
    expect(screen.getByTestId("todo-group-2026-12-05")).toBeInTheDocument();
    expect(screen.getByTestId("todo-group-2026-12-15")).toBeInTheDocument();

    fireEvent.change(groupSelect, { target: { value: "source" } });
    expect(screen.getByTestId("todo-group-events/2026-11-28T10-45-00.md")).toBeInTheDocument();
    expect(screen.getByTestId("todo-group-Projects/Project-Alpha.md")).toBeInTheDocument();
  });

  it("toggles todo optimistically and rolls back with error message on rejection", async () => {
    let rejectToggle!: (err: Error) => void;
    const onToggleTodo = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectToggle = reject;
        }),
    );

    render(
      <TodoBoardView
        todos={SAMPLE_TODOS}
        onToggleTodo={onToggleTodo}
        onOpenSource={vi.fn()}
        initialFilter="all"
      />,
    );

    const checkbox = screen.getByLabelText(
      /Toggle todo Finalize AES-256-GCM key derivation spec/i,
    ) as HTMLInputElement;
    expect(checkbox.checked).toBe(false);

    fireEvent.click(checkbox);
    // Optimistically checked immediately
    expect(checkbox.checked).toBe(true);
    expect(onToggleTodo).toHaveBeenCalledWith("todo-1", true);

    rejectToggle(new Error("disk write failed"));

    await waitFor(() => {
      expect(checkbox.checked).toBe(false);
    });
    expect(screen.getByRole("alert")).toHaveTextContent(/disk write failed/i);
  });

  it("calls onOpenSource when clicking a source badge", () => {
    const onOpenSource = vi.fn();
    render(
      <TodoBoardView
        todos={SAMPLE_TODOS}
        onToggleTodo={vi.fn()}
        onOpenSource={onOpenSource}
      />,
    );

    const sourceButton = screen.getByRole("button", {
      name: /Event 2026-11-28 10:45/i,
    });
    fireEvent.click(sourceButton);
    expect(onOpenSource).toHaveBeenCalledWith("events/2026-11-28T10-45-00.md");

    const noteSourceButton = screen.getByRole("button", {
      name: /\[\[Projects\/Project-Alpha\]\]/i,
    });
    fireEvent.click(noteSourceButton);
    expect(onOpenSource).toHaveBeenCalledWith("Projects/Project-Alpha.md");
  });

  it("renders custom todo properties via resolvePropertyRenderer", () => {
    render(
      <TodoBoardView
        todos={[
          {
            id: "t-prop",
            text: "Review PR",
            completed: false,
            sourcePath: "inbox.md",
            sourceLabel: "inbox",
            sourceType: "note",
            properties: { effort: "L", owner: "Darin" },
          },
        ]}
        onToggleTodo={vi.fn()}
        onOpenSource={vi.fn()}
        resolvePropertyRenderer={(key) =>
          key === "effort" ? ({ value }) => <strong>Effort:{value}</strong> : undefined
        }
      />,
    );

    expect(screen.getByText("Effort:L")).toBeInTheDocument();
    expect(screen.getByText("owner: Darin")).toBeInTheDocument();
  });

  it("supports grouping todos by priority in High -> Medium -> Low -> No Priority order", () => {
    render(
      <TodoBoardView
        todos={[
          {
            id: "p-none",
            text: "Unprioritized task",
            completed: false,
            sourcePath: "inbox.md",
            sourceLabel: "inbox",
            sourceType: "note",
          },
          {
            id: "p-low",
            text: "Low task",
            completed: false,
            priority: "Low",
            sourcePath: "inbox.md",
            sourceLabel: "inbox",
            sourceType: "note",
          },
          {
            id: "p-high",
            text: "High task",
            completed: false,
            priority: "High",
            sourcePath: "inbox.md",
            sourceLabel: "inbox",
            sourceType: "note",
          },
          {
            id: "p-med",
            text: "Medium task",
            completed: false,
            priority: "Medium",
            sourcePath: "inbox.md",
            sourceLabel: "inbox",
            sourceType: "note",
          },
        ]}
        onToggleTodo={vi.fn()}
        onOpenSource={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText(/Group todos by/i), {
      target: { value: "priority" },
    });

    const groups = screen.getAllByTestId(/^todo-group-/);
    expect(groups.map((g) => g.getAttribute("data-testid"))).toEqual([
      "todo-group-High",
      "todo-group-Medium",
      "todo-group-Low",
      "todo-group-No Priority",
    ]);
  });
});
