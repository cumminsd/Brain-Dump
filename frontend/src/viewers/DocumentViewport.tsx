import { useEffect, useState } from "react";
import { detectDocumentKind, fileNameOf } from "./documentTarget";
import { parsePptx } from "./parsers/pptx";
import { parseWorkbook } from "./parsers/workbook";
import type { PdfDocument, Sheet, Slide, ViewerDeps, ViewerState, ViewportMode } from "./types";
import { clamp, DEFAULT_ZOOM, zoomIn, zoomOut } from "./zoom";
import { DocxView } from "./views/DocxView";
import { HtmlView } from "./views/HtmlView";
import { ImageView, Lightbox } from "./views/ImageView";
import { PdfView } from "./views/PdfView";
import { SheetView } from "./views/SheetView";
import { SlideView } from "./views/SlideView";
import "./viewers.css";

type LoadedDocument =
  | { kind: "image"; url: string }
  | { kind: "pdf"; doc: PdfDocument }
  | { kind: "docx"; data: ArrayBuffer }
  | { kind: "sheet"; sheets: Sheet[] }
  | { kind: "pptx"; slides: Slide[] }
  | { kind: "html"; html?: string; srcUrl?: string };

type LoadState =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "ready"; document: LoadedDocument };

const IMAGE_MIME: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
  svg: "image/svg+xml",
};

const imageUrlCache = new WeakMap<ViewerDeps, Map<string, string>>();

function getCachedImageUrl(deps: ViewerDeps, relPath: string): string | undefined {
  return imageUrlCache.get(deps)?.get(relPath);
}

function setCachedImageUrl(deps: ViewerDeps, relPath: string, url: string): void {
  let map = imageUrlCache.get(deps);
  if (!map) {
    map = new Map();
    imageUrlCache.set(deps, map);
  }
  map.set(relPath, url);
}

function invalidateCachedImageUrl(deps: ViewerDeps, relPath: string): void {
  const map = imageUrlCache.get(deps);
  const existing = map?.get(relPath);
  if (existing) {
    map!.delete(relPath);
    URL.revokeObjectURL(existing);
  }
}

export interface DocumentViewportProps {
  relPath: string;
  /** `embed` = framed in-place viewport; `tab` = full-height tab body. */
  mode: ViewportMode;
  deps: ViewerDeps;
  /** Width hint (px) from `![[img.png|480]]`. */
  width?: number;
  /** Initial PDF page from `#page=N`; saved `initialState.pdfPage` wins. */
  page?: number;
  initialState?: ViewerState;
  onOpenInNewTab(relPath: string): void;
  onOpenInExternalApp(relPath: string): void;
  onViewerStateChange(state: ViewerState): void;
}

async function loadDocument(relPath: string, deps: ViewerDeps, reloadCount: number): Promise<LoadedDocument> {
  const kind = detectDocumentKind(relPath);
  if (kind === "unsupported") throw new Error(`Unsupported file type: ${fileNameOf(relPath)}`);
  if (kind === "html") {
    const embedUrl = deps.getHtmlEmbedUrl?.(relPath);
    if (embedUrl) {
      const sep = embedUrl.includes("?") ? "&" : "?";
      return { kind, srcUrl: reloadCount > 0 ? `${embedUrl}${sep}_v=${reloadCount}` : embedUrl };
    }
  }
  const data = await deps.loadFile(relPath);
  switch (kind) {
    case "image": {
      const ext = relPath.slice(relPath.lastIndexOf(".") + 1).toLowerCase();
      return { kind, url: URL.createObjectURL(new Blob([data], { type: IMAGE_MIME[ext] })) };
    }
    case "pdf":
      return { kind, doc: await deps.pdf.open(data) };
    case "docx":
      return { kind, data };
    case "sheet":
      return { kind, sheets: await parseWorkbook(data) };
    case "pptx":
      return { kind, slides: await parsePptx(data) };
    case "html":
      return { kind, html: new TextDecoder("utf-8").decode(data) };
  }
}

function releaseDocument(document: LoadedDocument, preserveCachedImage = false): void {
  if (document.kind === "image" && !preserveCachedImage) URL.revokeObjectURL(document.url);
  if (document.kind === "pdf") document.doc.destroy();
}

export function DocumentViewport({
  relPath,
  mode,
  deps,
  width,
  page,
  initialState,
  onOpenInNewTab,
  onOpenInExternalApp,
  onViewerStateChange,
}: DocumentViewportProps) {
  const [load, setLoad] = useState<LoadState>(() => {
    if (detectDocumentKind(relPath) === "image") {
      const cachedUrl = getCachedImageUrl(deps, relPath);
      if (cachedUrl) {
        return { status: "ready", document: { kind: "image", url: cachedUrl } };
      }
    }
    return { status: "loading" };
  });
  const [state, setState] = useState<ViewerState>(initialState ?? {});
  const [search, setSearch] = useState("");
  const [pageText, setPageText] = useState<string | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [reloadCount, setReloadCount] = useState(0);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const onAssetUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<{ path?: string }>).detail;
      if (detail?.path === relPath) {
        invalidateCachedImageUrl(deps, relPath);
        setReloadCount((c) => c + 1);
      }
    };
    window.addEventListener("braindump:asset-updated", onAssetUpdated);
    return () => window.removeEventListener("braindump:asset-updated", onAssetUpdated);
  }, [deps, relPath]);

  useEffect(() => {
    if (reloadCount === 0 && detectDocumentKind(relPath) === "image") {
      const cachedUrl = getCachedImageUrl(deps, relPath);
      if (cachedUrl) {
        setLoad({ status: "ready", document: { kind: "image", url: cachedUrl } });
        return undefined;
      }
    }
    let cancelled = false;
    let loaded: LoadedDocument | undefined;
    setLoad({ status: "loading" });
    loadDocument(relPath, deps, reloadCount).then(
      (document) => {
        if (cancelled) return releaseDocument(document);
        if (document.kind === "image") {
          setCachedImageUrl(deps, relPath, document.url);
        }
        loaded = document;
        setLoad({ status: "ready", document });
      },
      (err: unknown) => {
        if (!cancelled) setLoad({ status: "error", message: (err as Error).message });
      },
    );
    return () => {
      cancelled = true;
      if (loaded) releaseDocument(loaded, loaded.kind === "image");
    };
  }, [relPath, deps, reloadCount]);

  const update = (patch: Partial<ViewerState>) => {
    const next = { ...state, ...patch };
    setState(next);
    onViewerStateChange(next);
  };

  const zoom = state.zoom ?? DEFAULT_ZOOM;
  const name = fileNameOf(relPath);
  const document = load.status === "ready" ? load.document : undefined;

  const pdfPages = document?.kind === "pdf" ? document.doc.numPages : 0;
  const pdfPage = clamp(state.pdfPage ?? page ?? 1, 1, Math.max(pdfPages, 1));
  const slideCount = document?.kind === "pptx" ? document.slides.length : 0;
  const slide = clamp(state.slide ?? 1, 1, Math.max(slideCount, 1));
  const sheetNames = document?.kind === "sheet" ? document.sheets.map((s) => s.name) : [];
  const activeSheet =
    state.activeSheet && sheetNames.includes(state.activeSheet) ? state.activeSheet : sheetNames[0];

  const goToPage = (n: number) => update({ pdfPage: clamp(n, 1, pdfPages) });
  const goToSlide = (n: number) => update({ slide: clamp(n, 1, slideCount) });

  return (
    <div className="bd-viewport" data-mode={mode} data-kind={detectDocumentKind(relPath)}>
      <div className="bd-header" role="toolbar" aria-label={`${name} viewer controls`}>
        <span className="bd-title">{name}</span>

        {document?.kind === "pdf" && (
          <>
            <button type="button" aria-label="Previous page" disabled={pdfPage <= 1} onClick={() => goToPage(pdfPage - 1)}>
              ‹
            </button>
            <input
              type="number"
              aria-label="Page number"
              min={1}
              max={pdfPages}
              value={pageText ?? pdfPage}
              onChange={(e) => setPageText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== "Enter") return;
                const n = Number(pageText ?? pdfPage);
                if (Number.isFinite(n)) goToPage(Math.round(n));
                setPageText(null);
              }}
              onBlur={() => setPageText(null)}
            />
            <span>{`Page ${pdfPage} / ${pdfPages}`}</span>
            <button type="button" aria-label="Next page" disabled={pdfPage >= pdfPages} onClick={() => goToPage(pdfPage + 1)}>
              ›
            </button>
          </>
        )}

        {document?.kind === "pptx" && (
          <>
            <button type="button" aria-label="Previous slide" disabled={slide <= 1} onClick={() => goToSlide(slide - 1)}>
              ‹
            </button>
            <span>{`Slide ${slide} / ${slideCount}`}</span>
            <button type="button" aria-label="Next slide" disabled={slide >= slideCount} onClick={() => goToSlide(slide + 1)}>
              ›
            </button>
          </>
        )}

        {document && document.kind !== "sheet" && document.kind !== "html" && (
          <>
            <button type="button" aria-label="Zoom out" onClick={() => update({ zoom: zoomOut(zoom) })}>
              −
            </button>
            <span>{`${Math.round(zoom * 100)}%`}</span>
            <button type="button" aria-label="Zoom in" onClick={() => update({ zoom: zoomIn(zoom) })}>
              +
            </button>
          </>
        )}

        {document?.kind === "image" && (
          <button type="button" aria-label="Expand" onClick={() => setExpanded(true)}>
            ⤢
          </button>
        )}

        <span className="bd-spacer" />
        <button type="button" aria-label="Open in Tab" onClick={() => onOpenInNewTab(relPath)}>
          Open in Tab ↗
        </button>
        <button type="button" aria-label="Open in External App" onClick={() => onOpenInExternalApp(relPath)}>
          Open in External App ⎋
        </button>
      </div>

      <div className="bd-body">
        {load.status === "loading" && <p role="status">Loading {name}…</p>}
        {load.status === "error" && <p role="alert">{load.message}</p>}
        {document?.kind === "image" && (
          <>
            <ImageView url={document.url} alt={name} zoom={zoom} width={width} />
            {expanded && (
              <Lightbox
                url={document.url}
                alt={name}
                initialZoom={1}
                zoomIn={zoomIn}
                zoomOut={zoomOut}
                onClose={() => setExpanded(false)}
              />
            )}
          </>
        )}
        {document?.kind === "pdf" && <PdfView doc={document.doc} page={pdfPage} zoom={zoom} />}
        {document?.kind === "docx" && <DocxView data={document.data} render={deps.renderDocx} zoom={zoom} />}
        {document?.kind === "sheet" && (
          <SheetView
            sheets={document.sheets}
            activeSheet={activeSheet}
            search={search}
            onSelectSheet={(sheetName) => update({ activeSheet: sheetName })}
            onSearchChange={setSearch}
          />
        )}
        {document?.kind === "pptx" && (
          <SlideView
            slides={document.slides}
            current={slide}
            zoom={zoom}
            onSelect={goToSlide}
            showFilmstrip={mode !== "embed"}
          />
        )}
        {document?.kind === "html" && (
          <HtmlView html={document.html} srcUrl={document.srcUrl} title={name} mode={mode} />
        )}
      </div>
    </div>
  );
}
