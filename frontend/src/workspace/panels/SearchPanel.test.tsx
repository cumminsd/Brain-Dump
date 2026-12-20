import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { SearchPanel } from "./SearchPanel";

describe("SearchPanel", () => {
  it("submits a search query, renders keyword and semantic hits, and opens clicked hit", async () => {
    const onSearch = vi.fn().mockResolvedValue([
      {
        path: "notes/roadmap.md",
        title: "Roadmap",
        snippet: "Launch <mark>Okta</mark> SSO in Q4",
        lineNumber: 12,
        matchType: "hybrid",
        similarity: 0.91,
      },
    ]);
    const onOpenUri = vi.fn();

    render(
      <SearchPanel
        onSearch={onSearch}
        onOpenUri={onOpenUri}
        semanticIndexState="indexed"
      />,
    );

    const input = screen.getByLabelText("Search notes");
    fireEvent.change(input, { target: { value: "Okta" } });
    fireEvent.submit(input.closest("form")!);

    await waitFor(() => {
      expect(onSearch).toHaveBeenCalledWith("Okta");
    });

    expect(await screen.findByText("notes/roadmap.md")).toBeInTheDocument();
    expect(screen.getByText(/Keyword \+ Semantic \(91%\)/)).toBeInTheDocument();
    expect(screen.getByText("Launch Okta SSO in Q4")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /notes\/roadmap\.md/i }));
    expect(onOpenUri).toHaveBeenCalledWith("notes/roadmap.md", "Roadmap");
  });

  it("shows semantic indexing progress bar when semanticIndexState is indexing", () => {
    render(
      <SearchPanel
        semanticIndexState="indexing"
        semanticIndexProgress={{ completed: 3, total: 6 }}
      />,
    );

    expect(screen.getByTestId("search-semantic-indexing")).toHaveTextContent(
      "Indexing semantic search... (3 / 6)",
    );
    expect(screen.getByRole("progressbar", { name: "Semantic indexing progress" })).toHaveAttribute(
      "aria-valuenow",
      "3",
    );
  });

  it("renders Exact match badge when hit.matchType is exact", async () => {
    const onSearch = vi.fn().mockResolvedValue([
      {
        path: "notes/exact.md",
        title: "Exact",
        snippet: "Exact phrase match",
        lineNumber: 1,
        matchType: "exact",
      },
    ]);

    render(<SearchPanel onSearch={onSearch} />);

    const input = screen.getByLabelText("Search notes");
    fireEvent.change(input, { target: { value: "Exact phrase" } });
    fireEvent.submit(input.closest("form")!);

    expect(await screen.findByText("Exact match")).toBeInTheDocument();
  });

  it("keeps the search header stationary outside the scrollable results container and reserves a stable status slot", async () => {
    let resolveSearch!: (hits: Array<{ path: string; title: string; lineNumber: number; snippet: string }>) => void;
    const onSearch = vi.fn().mockImplementation(
      () => new Promise((resolve) => {
        resolveSearch = resolve;
      }),
    );

    render(<SearchPanel onSearch={onSearch} />);

    const header = screen.getByTestId("search-panel-header");
    const scrollContainer = screen.getByTestId("search-results-scroll");
    const statusSlot = screen.getByTestId("search-status-slot");

    expect(header).not.toContainElement(scrollContainer);
    expect(scrollContainer).not.toContainElement(header);
    expect(scrollContainer).toHaveStyle({ overflowY: "auto" });
    expect(statusSlot).toBeInTheDocument();
    expect(statusSlot.textContent).toBe("");

    const input = screen.getByLabelText("Search notes");
    fireEvent.change(input, { target: { value: "notes" } });
    fireEvent.submit(input.closest("form")!);

    expect(screen.getByTestId("search-status-slot")).toHaveTextContent("Searching...");

    resolveSearch([{ path: "notes/a.md", title: "A", lineNumber: 1, snippet: "hit" }]);
    await waitFor(() => expect(screen.getByText("notes/a.md")).toBeInTheDocument());
    expect(screen.getByTestId("search-status-slot").textContent).toBe("");
  });
});
