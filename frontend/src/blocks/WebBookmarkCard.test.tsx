import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { WebBookmarkCard, type BookmarkMetadata } from "./index";

afterEach(() => {
  cleanup();
});

describe("WebBookmarkCard — Cached Metadata, Loading/Offline Fallbacks & Safe Browser Launch", () => {
  const cachedMeta: BookmarkMetadata = {
    url: "https://gocloud.dev/howto/blob/",
    domain: "gocloud.dev",
    title: "Go Cloud Development Kit — Generic Blob Storage",
    description: "Vendor-agnostic Go APIs for AWS S3, GCP GCS, and Azure Blob.",
    faviconDataUrl: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
  };

  it("renders cached bookmark metadata including favicon, title, domain, description, and opens external URL", () => {
    const onOpenExternalUrl = vi.fn();

    render(
      <WebBookmarkCard
        url={cachedMeta.url}
        fallbackTitle="Go CDK"
        metadata={cachedMeta}
        onOpenExternalUrl={onOpenExternalUrl}
      />,
    );

    expect(
      screen.getByText("Go Cloud Development Kit — Generic Blob Storage"),
    ).toBeInTheDocument();
    expect(screen.getByText(/gocloud\.dev/)).toBeInTheDocument();
    expect(
      screen.getByText(/Vendor-agnostic Go APIs for AWS S3/i),
    ).toBeInTheDocument();

    const favicon = screen.getByTestId("bookmark-favicon") as HTMLImageElement;
    expect(favicon.src).toBe(cachedMeta.faviconDataUrl);

    fireEvent.click(screen.getByRole("button", { name: /Open in Browser/i }));
    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://gocloud.dev/howto/blob/");
  });

  it("renders graceful loading state and resolves metadata via injected fetchMetadata port", async () => {
    let resolveMeta!: (meta: BookmarkMetadata) => void;
    const fetchMetadata = vi.fn(
      () =>
        new Promise<BookmarkMetadata>((resolve) => {
          resolveMeta = resolve;
        }),
    );
    const onOpenExternalUrl = vi.fn();

    render(
      <WebBookmarkCard
        url="https://modernc.org/sqlite"
        fallbackTitle="SQLite Pure Go"
        fetchMetadata={fetchMetadata}
        onOpenExternalUrl={onOpenExternalUrl}
      />,
    );

    expect(screen.getByTestId("bookmark-loading-badge")).toBeInTheDocument();
    expect(screen.getByText("SQLite Pure Go")).toBeInTheDocument();

    resolveMeta({
      url: "https://modernc.org/sqlite",
      domain: "modernc.org",
      title: "modernc.org/sqlite — CGo-free SQLite",
      description: "Pure Go SQLite driver with FTS5 support.",
    });

    await waitFor(() => {
      expect(
        screen.getByText("modernc.org/sqlite — CGo-free SQLite"),
      ).toBeInTheDocument();
    });
    expect(screen.queryByTestId("bookmark-loading-badge")).not.toBeInTheDocument();
  });

  it("renders graceful offline fallback when offline or metadata fetch fails while keeping Open in Browser working", async () => {
    const fetchMetadata = vi.fn().mockRejectedValue(new Error("Network unreachable"));
    const onOpenExternalUrl = vi.fn();

    render(
      <WebBookmarkCard
        url="https://wails.io/docs/next/"
        fallbackTitle="Wails v3 Docs"
        fetchMetadata={fetchMetadata}
        onOpenExternalUrl={onOpenExternalUrl}
      />,
    );

    const offlineBadge = await screen.findByTestId("bookmark-offline-badge");
    expect(offlineBadge).toHaveTextContent(/Offline/i);
    expect(screen.getByText("Wails v3 Docs")).toBeInTheDocument();
    expect(screen.getByText(/wails\.io/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Open in Browser/i }));
    expect(onOpenExternalUrl).toHaveBeenCalledWith("https://wails.io/docs/next/");
  });

  it("enforces http/https security allowlist and blocks unsafe URL schemes", () => {
    const onOpenExternalUrl = vi.fn();

    render(
      <WebBookmarkCard
        url="javascript:alert('xss')"
        fallbackTitle="Malicious Link"
        onOpenExternalUrl={onOpenExternalUrl}
      />,
    );

    expect(screen.getByRole("alert")).toHaveTextContent(/Blocked unsafe URL/i);
    const openBtn = screen.getByRole("button", { name: /Open in Browser/i });
    expect(openBtn).toBeDisabled();
    fireEvent.click(openBtn);
    expect(onOpenExternalUrl).not.toHaveBeenCalled();
  });

  it.each(["image/svg+xml", "image/svg+xml;charset=utf-8", "text/html", "image/bmp"])(
    "does not render %s data URLs as favicons",
    (mime) => {
      render(
        <WebBookmarkCard
          url="https://example.com/"
          metadata={{ ...cachedMeta, faviconDataUrl: `data:${mime},%3Csvg%3E` }}
        />,
      );
      expect(screen.queryByTestId("bookmark-favicon")).toBeNull();
    },
  );

  it.each(["png", "jpeg", "gif", "webp", "x-icon", "vnd.microsoft.icon"])("renders data:image/%s favicons", (type) => {
    render(
      <WebBookmarkCard
        url="https://example.com/"
        metadata={{ ...cachedMeta, faviconDataUrl: `data:image/${type};base64,AAAA` }}
      />,
    );
    expect(screen.getByTestId("bookmark-favicon")).toBeInTheDocument();
  });
});
