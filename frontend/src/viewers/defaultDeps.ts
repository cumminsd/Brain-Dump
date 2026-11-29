import { renderDocxWithDocxPreview } from "./engines/docxEngine";
import { createPdfJsEngine } from "./engines/pdfEngine";
import type { ViewerDeps } from "./types";

/** Composition-root helper: production engines plus the host-supplied file loader. */
export function createViewerDeps(loadFile: ViewerDeps["loadFile"]): ViewerDeps {
  return { loadFile, pdf: createPdfJsEngine(), renderDocx: renderDocxWithDocxPreview };
}
