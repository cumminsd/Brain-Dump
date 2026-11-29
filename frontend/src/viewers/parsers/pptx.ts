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

async function imageDataUrl(zip: JSZip, target: string): Promise<string | undefined> {
  // Targets are relative to ppt/slides/, e.g. "../media/image1.png".
  const path = `ppt/${target.replace(/^\.\.\//, "")}`;
  const file = zip.file(path);
  const mime = MIME_BY_EXTENSION[path.slice(path.lastIndexOf(".") + 1).toLowerCase()];
  if (!file || !mime) return undefined;
  return `data:${mime};base64,${await file.async("base64")}`;
}

/** Parses a .pptx archive into ordered slides (text paragraphs + embedded images). */
export async function parsePptx(data: ArrayBuffer): Promise<Slide[]> {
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

  return Promise.all(
    slideNumbers.map(async (n) => {
      const xml = await zip.file(`ppt/slides/slide${n}.xml`)!.async("string");
      const relsFile = zip.file(`ppt/slides/_rels/slide${n}.xml.rels`);
      const targets = relsFile ? imageTargetsOf(await relsFile.async("string")) : [];
      const images = (await Promise.all(targets.map((t) => imageDataUrl(zip, t)))).filter(
        (url): url is string => url !== undefined,
      );
      return { paragraphs: paragraphsOf(xml), images };
    }),
  );
}
