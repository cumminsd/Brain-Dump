import { renderAsync } from "docx-preview";
import type { DocxRenderer } from "../types";

const SAFE_HREF = /^(https?:|mailto:|#)/i;

/** Documents are untrusted: drop any link whose scheme is not http(s), mailto or an in-page anchor. */
export function sanitizeLinks(container: HTMLElement): void {
  container.querySelectorAll("a[href]").forEach((a) => {
    if (!SAFE_HREF.test((a.getAttribute("href") ?? "").trim())) a.removeAttribute("href");
  });
}

export const renderDocxWithDocxPreview: DocxRenderer = async (data, container) => {
  await renderAsync(data, container, container, {
    className: "bd-docx",
    breakPages: true,
    ignoreLastRenderedPageBreak: true,
    // altChunk parts embed arbitrary HTML from the document; never render them.
    renderAltChunks: false,
  });
  sanitizeLinks(container);
};
