/** Viewport state persisted by SessionManager. Structurally compatible with workspace ViewerState. */
export interface ViewerState {
  pdfPage?: number;
  zoom?: number;
  activeSheet?: string;
  /** 1-based slide index for PowerPoint decks. */
  slide?: number;
}

export type DocumentKind = "image" | "pdf" | "docx" | "sheet" | "pptx" | "unsupported";

/** `link` is rendered by DocumentLinkChip; `embed` and `tab` by DocumentViewport. */
export type ViewportMode = "embed" | "tab";

export interface PdfDocument {
  readonly numPages: number;
  /**
   * Draws 1-based `page` onto `canvas` at `scale`. Aborting `signal` cancels the
   * in-flight render; the returned promise then settles without drawing.
   */
  renderPage(page: number, canvas: HTMLCanvasElement, scale: number, signal?: AbortSignal): Promise<void>;
  destroy(): void;
}

/** Port over the PDF engine so tests never touch pdf.js workers. */
export interface PdfEngine {
  open(data: ArrayBuffer): Promise<PdfDocument>;
}

/** Port over the Word renderer. Must render read-only into `container`. */
export type DocxRenderer = (data: ArrayBuffer, container: HTMLElement) => Promise<void>;

export interface ViewerDeps {
  /** Reads a Mind-relative file's bytes. */
  loadFile(relPath: string): Promise<ArrayBuffer>;
  pdf: PdfEngine;
  renderDocx: DocxRenderer;
}

export interface Sheet {
  name: string;
  rows: string[][];
}

export interface Slide {
  paragraphs: string[];
  /** data: URLs of images embedded in the slide. */
  images: string[];
}
