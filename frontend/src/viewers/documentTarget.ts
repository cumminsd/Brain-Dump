import type { DocumentKind } from "./types";

const KIND_BY_EXTENSION: Record<string, DocumentKind> = {
  png: "image",
  jpg: "image",
  jpeg: "image",
  gif: "image",
  webp: "image",
  svg: "image",
  pdf: "pdf",
  docx: "docx",
  xlsx: "sheet",
  xls: "sheet",
  csv: "sheet",
  pptx: "pptx",
  html: "html",
  htm: "html",
};

export function detectDocumentKind(relPath: string): DocumentKind {
  const dot = relPath.lastIndexOf(".");
  if (dot < 0) return "unsupported";
  return KIND_BY_EXTENSION[relPath.slice(dot + 1).toLowerCase()] ?? "unsupported";
}

export function fileNameOf(relPath: string): string {
  return relPath.slice(relPath.lastIndexOf("/") + 1);
}

export interface DocumentTarget {
  relPath: string;
  page?: number;
  width?: number;
}

function positiveInt(text: string): number | undefined {
  return /^\d+$/.test(text) && Number(text) > 0 ? Number(text) : undefined;
}

/** Parses the inside of `![[...]]`: `path[#page=N][|width]`. */
export function parseDocumentTarget(raw: string): DocumentTarget {
  const [pathAndFragment, widthText] = raw.split("|");
  const [relPath, fragment] = pathAndFragment.split("#");
  const target: DocumentTarget = { relPath };
  const page = fragment?.startsWith("page=") ? positiveInt(fragment.slice(5)) : undefined;
  if (page !== undefined) target.page = page;
  const width = widthText === undefined ? undefined : positiveInt(widthText);
  if (width !== undefined) target.width = width;
  return target;
}
