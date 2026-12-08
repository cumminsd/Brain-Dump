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
});
