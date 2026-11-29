import JSZip from "jszip";
import type { Slide } from "../types";

const MIME_BY_EXTENSION: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
  svg: "image/svg+xml",
};

export const MAX_PPTX_SLIDES = 200;
export const MAX_PPTX_UNCOMPRESSED_BYTES = 50 * 1024 * 1024;

export interface PptxLimits {
  maxSlides?: number;
  maxUncompressedBytes?: number;
}

/** Charges every inflated entry against a shared budget so a zip bomb fails fast. */
class ByteBudget {
  private used = 0;
  constructor(private readonly limit: number) {}

  async read(file: JSZip.JSZipObject, type: "string" | "base64"): Promise<string> {
    // JSZip records the declared size from the zip directory; check it before inflating.
    const declared = (file as unknown as { _data?: { uncompressedSize?: number } })._data?.uncompressedSize ?? 0;
    this.charge(declared);
    const out = await file.async(type);
    // Declared sizes can lie, so also charge what actually came out (base64 is 4/3 the raw size).
    this.charge(type === "base64" ? Math.floor((out.length * 3) / 4) - declared : out.length - declared);
    return out;
  }

  private charge(bytes: number): void {
    this.used += Math.max(0, bytes);
    if (this.used > this.limit) throw new Error("Could not read presentation: file is too large when uncompressed");
  }
}

const SLIDE_PATH = /^ppt\/slides\/slide(\d+)\.xml$/;
const IMAGE_REL_TYPE = "/relationships/image";

function paragraphsOf(xml: string): string[] {
  const doc = new DOMParser().parseFromString(xml, "application/xml");
  return Array.from(doc.getElementsByTagName("a:p"))
    .map((p) =>
      Array.from(p.getElementsByTagName("a:t"))
        .map((t) => t.textContent ?? "")
        .join(""),
    )
    .filter((text) => text.length > 0);
}

function imageTargetsOf(relsXml: string): string[] {
  const doc = new DOMParser().parseFromString(relsXml, "application/xml");
  return Array.from(doc.getElementsByTagName("Relationship"))
    .filter((rel) => rel.getAttribute("Type")?.endsWith(IMAGE_REL_TYPE))
    .map((rel) => rel.getAttribute("Target") ?? "")
    .filter((target) => target.length > 0);
}

async function imageDataUrl(zip: JSZip, budget: ByteBudget, target: string): Promise<string | undefined> {
  // Targets are relative to ppt/slides/, e.g. "../media/image1.png".
  const path = `ppt/${target.replace(/^\.\.\//, "")}`;
  const file = zip.file(path);
  const mime = MIME_BY_EXTENSION[path.slice(path.lastIndexOf(".") + 1).toLowerCase()];
  if (!file || !mime) return undefined;
  return `data:${mime};base64,${await budget.read(file, "base64")}`;
}

/** Parses a .pptx archive into ordered slides (text paragraphs + embedded images). */
export async function parsePptx(data: ArrayBuffer, limits: PptxLimits = {}): Promise<Slide[]> {
  const { maxSlides = MAX_PPTX_SLIDES, maxUncompressedBytes = MAX_PPTX_UNCOMPRESSED_BYTES } = limits;
  let zip: JSZip;
  try {
    zip = await JSZip.loadAsync(data);
  } catch (err) {
    throw new Error(`Could not read presentation: ${(err as Error).message}`);
  }
  const slideNumbers = Object.keys(zip.files)
    .map((name) => SLIDE_PATH.exec(name)?.[1])
    .filter((n): n is string => n !== undefined)
    .map(Number)
    .sort((a, b) => a - b);
  if (slideNumbers.length === 0) throw new Error("Could not read presentation: no slides found");

  if (slideNumbers.length > maxSlides) {
    throw new Error(`Could not read presentation: too many slides (${slideNumbers.length}, maximum ${maxSlides})`);
  }

  const budget = new ByteBudget(maxUncompressedBytes);
  const slides: Slide[] = [];
  for (const n of slideNumbers) {
    const xml = await budget.read(zip.file(`ppt/slides/slide${n}.xml`)!, "string");
    const relsFile = zip.file(`ppt/slides/_rels/slide${n}.xml.rels`);
    const targets = relsFile ? imageTargetsOf(await budget.read(relsFile, "string")) : [];
    const images: string[] = [];
    for (const target of targets) {
      const url = await imageDataUrl(zip, budget, target);
      if (url !== undefined) images.push(url);
    }
    slides.push({ paragraphs: paragraphsOf(xml), images });
  }
  return slides;
}
