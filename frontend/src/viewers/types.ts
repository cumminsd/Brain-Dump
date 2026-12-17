/** Viewport state persisted by SessionManager. Structurally compatible with workspace ViewerState. */
export interface ViewerState {
  pdfPage?: number;
  zoom?: number;
  activeSheet?: string;
  /** 1-based slide index for PowerPoint decks. */
  slide?: number;
}

export type DocumentKind = "image" | "pdf" | "docx" | "sheet" | "pptx" | "html" | "unsupported";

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
  /** Optional host URL builder for serving .html/.htm assets in a sandboxed iframe without parent CSP inheritance. */
  getHtmlEmbedUrl?: (relPath: string) => string | null;
  pdf: PdfEngine;
  renderDocx: DocxRenderer;
}

export interface Sheet {
  name: string;
  rows: string[][];
}

export interface SlideTextRun {
  text: string;
  bold?: boolean;
  italic?: boolean;
  underline?: boolean;
  strike?: boolean;
  fontSizePt?: number;
  fontFamily?: string;
  color?: string;
}

export interface SlideParagraph {
  align?: "left" | "center" | "right" | "justify";
  bullet?: boolean;
  bulletChar?: string;
  level?: number;
  spaceBeforePt?: number;
  spaceAfterPt?: number;
  runs: SlideTextRun[];
}

export type ArrowEndType = "none" | "triangle" | "stealth" | "arrow" | "diamond" | "oval";

export type SlideElement =
  | {
      kind: "shape";
      x: number;
      y: number;
      w: number;
      h: number;
      shapeType?: string;
      fillColor?: string;
      fillGradient?: string;
      borderColor?: string;
      borderWidth?: number;
      borderRadius?: string;
      rotationDeg?: number;
      flipH?: boolean;
      flipV?: boolean;
      paddingPx?: { top: number; right: number; bottom: number; left: number };
      noWrap?: boolean;
      verticalAlign?: "top" | "middle" | "bottom";
      paragraphs: SlideParagraph[];
    }
  | {
      kind: "connector";
      /** Logical slide-pixel coordinates so markers and stroke widths never distort. */
      x1: number;
      y1: number;
      x2: number;
      y2: number;
      points?: Array<{ x: number; y: number }>;
      strokeColor: string;
      strokeWidth: number;
      dashStyle?: "solid" | "dash" | "dot" | "dashDot";
      headEnd?: ArrowEndType;
      tailEnd?: ArrowEndType;
    }
  | {
      kind: "image";
      x: number;
      y: number;
      w: number;
      h: number;
      src: string;
      alt?: string;
    }
  | {
      kind: "table";
      x: number;
      y: number;
      w: number;
      h: number;
      rows: {
        cells: {
          paragraphs: SlideParagraph[];
          fillColor?: string;
        }[];
      }[];
    };

export interface Slide {
  paragraphs: string[];
  /** data: URLs of images embedded in the slide. */
  images: string[];
  /** Logical slide width in px (derived from ppt/presentation.xml sldSz). */
  width?: number;
  /** Logical slide height in px (derived from ppt/presentation.xml sldSz). */
  height?: number;
  backgroundColor?: string;
  backgroundImage?: string;
  elements?: SlideElement[];
}
