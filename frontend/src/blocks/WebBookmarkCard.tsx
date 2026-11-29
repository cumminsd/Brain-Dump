import { useEffect, useState } from "react";
import { isSafeExternalUrl } from "./urlSafety";

/** Cached page metadata (persisted under .braindump/cache/bookmarks/). */
export interface BookmarkMetadata {
  url: string;
  domain: string;
  title: string;
  description?: string;
  faviconDataUrl?: string;
}

export interface WebBookmarkCardProps {
  url: string;
  fallbackTitle?: string;
  /** Already-cached metadata; when present no fetch happens. */
  metadata?: BookmarkMetadata;
  /** Injected port that loads (and caches) metadata. */
  fetchMetadata?: (url: string) => Promise<BookmarkMetadata>;
  /** Forces the offline fallback state without attempting a fetch. */
  offline?: boolean;
  onOpenExternalUrl?: (url: string) => void;
}

type FetchState =
  | { url: string; status: "loading" }
  | { url: string; status: "done"; metadata: BookmarkMetadata }
  | { url: string; status: "failed" };

// SVG is excluded on purpose: it can carry active content, rasters cannot.
const RASTER_FAVICON = /^data:image\/(png|jpeg|gif|webp|x-icon|vnd\.microsoft\.icon)[;,]/i;

function isRasterDataImage(url: string | undefined): boolean {
  return url !== undefined && RASTER_FAVICON.test(url);
}

function hostnameOf(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
}

export function WebBookmarkCard({
  url,
  fallbackTitle,
  metadata,
  fetchMetadata,
  offline = false,
  onOpenExternalUrl,
}: WebBookmarkCardProps) {
  const safe = isSafeExternalUrl(url);
  const shouldFetch = safe && !metadata && !offline && fetchMetadata !== undefined;
  const [fetched, setFetched] = useState<FetchState | null>(null);

  useEffect(() => {
    if (!shouldFetch) return;
    let cancelled = false;
    fetchMetadata(url).then(
      (meta) => !cancelled && setFetched({ url, status: "done", metadata: meta }),
      () => !cancelled && setFetched({ url, status: "failed" }),
    );
    return () => {
      cancelled = true;
    };
  }, [shouldFetch, fetchMetadata, url]);

  if (!safe) {
    return (
      <div className="bd-block bd-bookmark-card">
        <div role="alert" className="bd-error">
          Blocked unsafe URL: only http and https links can be opened.
        </div>
        <button type="button" disabled>
          Open in Browser
        </button>
      </div>
    );
  }

  const current = fetched?.url === url ? fetched : null;
  const meta = metadata ?? (current?.status === "done" ? current.metadata : undefined);
  const isLoading = shouldFetch && current === null;
  const isOffline = !meta && (offline || current?.status === "failed");
  const favicon = isRasterDataImage(meta?.faviconDataUrl) ? meta?.faviconDataUrl : undefined;

  return (
    <div className="bd-block bd-bookmark-card" data-testid="web-bookmark-card">
      {favicon && <img data-testid="bookmark-favicon" className="bd-favicon" src={favicon} alt="" />}
      <div className="bd-bookmark-text">
        <div className="bd-bookmark-title">{meta?.title ?? fallbackTitle ?? hostnameOf(url)}</div>
        <div className="bd-muted">{meta?.domain ?? hostnameOf(url)}</div>
        {meta?.description && <div className="bd-bookmark-description">{meta.description}</div>}
        {isLoading && (
          <span className="bd-badge" data-testid="bookmark-loading-badge" role="status">
            Loading preview…
          </span>
        )}
        {isOffline && (
          <span className="bd-badge" data-testid="bookmark-offline-badge" role="status">
            Offline — preview unavailable
          </span>
        )}
      </div>
      <button type="button" onClick={() => onOpenExternalUrl?.(url)}>
        Open in Browser
      </button>
    </div>
  );
}
