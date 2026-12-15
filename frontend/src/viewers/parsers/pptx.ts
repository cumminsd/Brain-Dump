import JSZip from "jszip";
import type { Slide, SlideElement, SlideParagraph, SlideTextRun } from "../types";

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
const DEFAULT_WIDTH_EMU = 9144000; // 960px @ 96dpi
const DEFAULT_HEIGHT_EMU = 5143500; // 540px @ 96dpi
const EMU_PER_PX = 9525;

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
const SLIDE_LAYOUT_REL_TYPE = "/relationships/slideLayout";
const SLIDE_MASTER_REL_TYPE = "/relationships/slideMaster";

type ThemeColors = Record<string, string>;

interface Transform {
  x: number;
  y: number;
  cx: number;
  cy: number;
}

function directChildren(el: Element, localName: string): Element[] {
  const out: Element[] = [];
  for (let i = 0; i < el.children.length; i++) {
    const child = el.children[i];
    if (child.localName === localName) out.push(child);
  }
  return out;
}

function firstChild(el: Element | Document, localName: string): Element | undefined {
  const root = "documentElement" in el ? el.documentElement : el;
  const children = root?.children;
  if (!children) return undefined;
  for (let i = 0; i < children.length; i++) {
    if (children[i].localName === localName) return children[i];
  }
  return undefined;
}

function findFirstDescendant(el: Element, localName: string): Element | undefined {
  for (let i = 0; i < el.children.length; i++) {
    const child = el.children[i];
    if (child.localName === localName) return child;
    const nested = findFirstDescendant(child, localName);
    if (nested) return nested;
  }
  return undefined;
}

function parseXml(xml: string): Document {
  return new DOMParser().parseFromString(xml, "application/xml");
}

function resolveRelPath(basePartPath: string, target: string): string {
  const cleanTarget = target.replace(/\\/g, "/");
  if (cleanTarget.startsWith("/")) return cleanTarget.slice(1);
  const baseDir = basePartPath.includes("/") ? basePartPath.slice(0, basePartPath.lastIndexOf("/")) : "";
  const parts = baseDir ? baseDir.split("/") : [];
  for (const seg of cleanTarget.split("/")) {
    if (!seg || seg === ".") continue;
    if (seg === "..") parts.pop();
    else parts.push(seg);
  }
  return parts.join("/");
}

function relsPathFor(partPath: string): string {
  const idx = partPath.lastIndexOf("/");
  if (idx < 0) return `_rels/${partPath}.rels`;
  return `${partPath.slice(0, idx)}/_rels/${partPath.slice(idx + 1)}.rels`;
}

function parseRels(relsXml: string): Map<string, { type: string; target: string }> {
  const map = new Map<string, { type: string; target: string }>();
  const doc = parseXml(relsXml);
  for (const rel of Array.from(doc.getElementsByTagName("Relationship"))) {
    const id = rel.getAttribute("Id") ?? "";
    const type = rel.getAttribute("Type") ?? "";
    const target = rel.getAttribute("Target") ?? "";
    if (id && target) map.set(id, { type, target });
  }
  return map;
}

function clampChannel(n: number): number {
  return Math.max(0, Math.min(255, Math.round(n)));
}

function applyColorModifiers(hex: string, colorEl: Element): string {
  const clean = hex.replace(/^#/, "");
  if (clean.length !== 6) return `#${clean}`;
  let r = parseInt(clean.slice(0, 2), 16);
  let g = parseInt(clean.slice(2, 4), 16);
  let b = parseInt(clean.slice(4, 6), 16);

  const lumModEl = firstChild(colorEl, "lumMod");
  const lumOffEl = firstChild(colorEl, "lumOff");
  const tintEl = firstChild(colorEl, "tint");
  const shadeEl = firstChild(colorEl, "shade");

  if (tintEl) {
    const pct = Number(tintEl.getAttribute("val") ?? "100000") / 100000;
    r = r * pct + 255 * (1 - pct);
    g = g * pct + 255 * (1 - pct);
    b = b * pct + 255 * (1 - pct);
  }
  if (shadeEl) {
    const pct = Number(shadeEl.getAttribute("val") ?? "100000") / 100000;
    r *= pct;
    g *= pct;
    b *= pct;
  }
  if (lumModEl || lumOffEl) {
    const mod = lumModEl ? Number(lumModEl.getAttribute("val") ?? "100000") / 100000 : 1;
    const off = lumOffEl ? Number(lumOffEl.getAttribute("val") ?? "0") / 100000 : 0;
    r = r * mod + 255 * off;
    g = g * mod + 255 * off;
    b = b * mod + 255 * off;
  }

  return `#${[r, g, b].map((c) => clampChannel(c).toString(16).padStart(2, "0").toUpperCase()).join("")}`;
}

function resolveColorElement(container: Element | undefined, theme: ThemeColors): string | undefined {
  if (!container) return undefined;
  const srgb = firstChild(container, "srgbClr");
  if (srgb) {
    const val = srgb.getAttribute("val");
    if (val) return applyColorModifiers(val, srgb);
  }
  const scheme = firstChild(container, "schemeClr");
  if (scheme) {
    const key = scheme.getAttribute("val") ?? "";
    const mapped = theme[key];
    if (mapped) return applyColorModifiers(mapped, scheme);
  }
  const sys = firstChild(container, "sysClr");
  if (sys) {
    const lastClr = sys.getAttribute("lastClr");
    if (lastClr) return applyColorModifiers(lastClr, sys);
  }
  return undefined;
}

function resolveSolidFill(el: Element | undefined, theme: ThemeColors): string | undefined {
  if (!el) return undefined;
  const solid = firstChild(el, "solidFill");
  return resolveColorElement(solid, theme);
}

function parseThemeColors(themeXml: string): ThemeColors {
  const colors: ThemeColors = {
    dk1: "000000",
    lt1: "FFFFFF",
    dk2: "1F2937",
    lt2: "F3F4F6",
    accent1: "3B82F6",
    accent2: "EF4444",
    accent3: "10B981",
    accent4: "8B5CF6",
    accent5: "06B6D4",
    accent6: "F59E0B",
    hlink: "2563EB",
    folHlink: "7C3AED",
  };
  const doc = parseXml(themeXml);
  const scheme = doc.getElementsByTagName("a:clrScheme")[0] ?? findFirstDescendant(doc.documentElement, "clrScheme");
  if (scheme) {
    for (let i = 0; i < scheme.children.length; i++) {
      const child = scheme.children[i];
      const srgb = firstChild(child, "srgbClr");
      const sys = firstChild(child, "sysClr");
      const val = srgb?.getAttribute("val") ?? sys?.getAttribute("lastClr");
      if (val) colors[child.localName] = val;
    }
  }
  colors.bg1 = colors.lt1;
  colors.bg2 = colors.lt2;
  colors.tx1 = colors.dk1;
  colors.tx2 = colors.dk2;
  return colors;
}

function parseTransform(xfrmEl: Element | undefined): Transform | undefined {
  if (!xfrmEl) return undefined;
  const off = firstChild(xfrmEl, "off");
  const ext = firstChild(xfrmEl, "ext");
  if (!off || !ext) return undefined;
  const x = Number(off.getAttribute("x") ?? "NaN");
  const y = Number(off.getAttribute("y") ?? "NaN");
  const cx = Number(ext.getAttribute("cx") ?? "NaN");
  const cy = Number(ext.getAttribute("cy") ?? "NaN");
  if ([x, y, cx, cy].some((n) => Number.isNaN(n))) return undefined;
  return { x, y, cx, cy };
}

function mapToSlidePercent(
  t: Transform,
  slideW: number,
  slideH: number,
  group?: { off: Transform; chOff: Transform },
): { x: number; y: number; w: number; h: number } {
  let x = t.x;
  let y = t.y;
  let cx = t.cx;
  let cy = t.cy;
  if (group && group.chOff.cx > 0 && group.chOff.cy > 0) {
    const sx = group.off.cx / group.chOff.cx;
    const sy = group.off.cy / group.chOff.cy;
    x = group.off.x + (x - group.chOff.x) * sx;
    y = group.off.y + (y - group.chOff.y) * sy;
    cx *= sx;
    cy *= sy;
  }
  return {
    x: (x / slideW) * 100,
    y: (y / slideH) * 100,
    w: (cx / slideW) * 100,
    h: (cy / slideH) * 100,
  };
}

function parseParagraphs(txBody: Element | undefined, theme: ThemeColors): SlideParagraph[] {
  if (!txBody) return [];
  const paragraphs: SlideParagraph[] = [];
  for (const pEl of directChildren(txBody, "p")) {
    const pPr = firstChild(pEl, "pPr");
    const algnAttr = pPr?.getAttribute("algn");
    const align: SlideParagraph["align"] =
      algnAttr === "ctr" ? "center" : algnAttr === "r" ? "right" : algnAttr === "just" ? "justify" : "left";
    const hasBullet =
      Boolean(pPr && (firstChild(pPr, "buChar") || firstChild(pPr, "buAutoNum"))) &&
      !Boolean(pPr && firstChild(pPr, "buNone"));

    const runs: SlideTextRun[] = [];
    for (let i = 0; i < pEl.children.length; i++) {
      const child = pEl.children[i];
      if (child.localName === "r") {
        const tEl = firstChild(child, "t");
        const text = tEl?.textContent ?? "";
        if (!text) continue;
        const rPr = firstChild(child, "rPr");
        const szRaw = rPr?.getAttribute("sz");
        const fontSizePt = szRaw ? Number(szRaw) / 100 : undefined;
        const bold = rPr?.getAttribute("b") === "1" || rPr?.getAttribute("b") === "true";
        const italic = rPr?.getAttribute("i") === "1" || rPr?.getAttribute("i") === "true";
        const underline = Boolean(rPr?.getAttribute("u") && rPr.getAttribute("u") !== "none");
        const color = resolveSolidFill(rPr, theme);
        runs.push({
          text,
          ...(bold ? { bold: true } : {}),
          ...(italic ? { italic: true } : {}),
          ...(underline ? { underline: true } : {}),
          ...(fontSizePt && !Number.isNaN(fontSizePt) ? { fontSizePt } : {}),
          ...(color ? { color } : {}),
        });
      } else if (child.localName === "br") {
        runs.push({ text: "\n" });
      }
    }
    if (runs.length > 0) {
      paragraphs.push({ align, ...(hasBullet ? { bullet: true } : {}), runs });
    }
  }
  return paragraphs;
}

function collectParagraphStrings(xml: string): string[] {
  const doc = parseXml(xml);
  return Array.from(doc.getElementsByTagName("a:p"))
    .map((p) =>
      Array.from(p.getElementsByTagName("a:t"))
        .map((t) => t.textContent ?? "")
        .join(""),
    )
    .filter((text) => text.length > 0);
}

function imageTargetsOf(relsXml: string): string[] {
  const doc = parseXml(relsXml);
  return Array.from(doc.getElementsByTagName("Relationship"))
    .filter((rel) => rel.getAttribute("Type")?.endsWith(IMAGE_REL_TYPE))
    .map((rel) => rel.getAttribute("Target") ?? "")
    .filter((target) => target.length > 0);
}

async function loadImageDataUrl(
  zip: JSZip,
  budget: ByteBudget,
  cache: Map<string, string>,
  partPath: string,
): Promise<string | undefined> {
  const cached = cache.get(partPath);
  if (cached !== undefined) return cached;
  const file = zip.file(partPath);
  const mime = MIME_BY_EXTENSION[partPath.slice(partPath.lastIndexOf(".") + 1).toLowerCase()];
  if (!file || !mime) return undefined;
  const url = `data:${mime};base64,${await budget.read(file, "base64")}`;
  cache.set(partPath, url);
  return url;
}

async function extractBackground(
  doc: Document,
  partPath: string,
  rels: Map<string, { type: string; target: string }>,
  zip: JSZip,
  budget: ByteBudget,
  imageCache: Map<string, string>,
  theme: ThemeColors,
): Promise<{ backgroundColor?: string; backgroundImage?: string }> {
  const cSld = firstChild(doc.documentElement, "cSld");
  const bg = cSld ? firstChild(cSld, "bg") : undefined;
  if (!bg) return {};
  const bgPr = firstChild(bg, "bgPr");
  if (bgPr) {
    const color = resolveSolidFill(bgPr, theme);
    const blipFill = firstChild(bgPr, "blipFill");
    const blip = blipFill ? firstChild(blipFill, "blip") : undefined;
    const embedId = blip?.getAttribute("r:embed") ?? blip?.getAttribute("embed");
    if (embedId && rels.has(embedId)) {
      const imgPath = resolveRelPath(partPath, rels.get(embedId)!.target);
      const backgroundImage = await loadImageDataUrl(zip, budget, imageCache, imgPath);
      return { backgroundColor: color, backgroundImage };
    }
    if (color) return { backgroundColor: color };
  }
  const bgRef = firstChild(bg, "bgRef");
  if (bgRef) {
    const color = resolveColorElement(bgRef, theme);
    if (color) return { backgroundColor: color };
  }
  return {};
}

async function parseShapeTree(
  spTree: Element,
  slidePartPath: string,
  rels: Map<string, { type: string; target: string }>,
  zip: JSZip,
  budget: ByteBudget,
  imageCache: Map<string, string>,
  theme: ThemeColors,
  slideW: number,
  slideH: number,
  elements: SlideElement[],
  group?: { off: Transform; chOff: Transform },
): Promise<void> {
  for (let i = 0; i < spTree.children.length; i++) {
    const node = spTree.children[i];
    if (node.localName === "sp") {
      const spPr = firstChild(node, "spPr");
      const xfrm = spPr ? firstChild(spPr, "xfrm") : undefined;
      const t = parseTransform(xfrm);
      if (!t || t.cx <= 0 || t.cy <= 0) continue;
      const box = mapToSlidePercent(t, slideW, slideH, group);

      const fillColor = resolveSolidFill(spPr, theme);
      const ln = spPr ? firstChild(spPr, "ln") : undefined;
      const borderColor = resolveSolidFill(ln, theme);
      const borderWidthEmu = ln?.getAttribute("w") ? Number(ln.getAttribute("w")) : 0;
      const borderWidth = borderWidthEmu > 0 ? Math.max(1, Math.round(borderWidthEmu / EMU_PER_PX)) : borderColor ? 1 : undefined;
      const prstGeom = spPr ? firstChild(spPr, "prstGeom")?.getAttribute("prst") : undefined;
      const borderRadius = prstGeom === "ellipse" ? "50%" : prstGeom === "roundRect" ? "8px" : undefined;

      const txBody = firstChild(node, "txBody");
      const bodyPr = txBody ? firstChild(txBody, "bodyPr") : undefined;
      const anchor = bodyPr?.getAttribute("anchor");
      const verticalAlign = anchor === "ctr" ? "middle" : anchor === "b" ? "bottom" : "top";
      const paragraphs = parseParagraphs(txBody, theme);

      if (!fillColor && !borderColor && paragraphs.length === 0) continue;
      elements.push({
        kind: "shape",
        ...box,
        ...(fillColor ? { fillColor } : {}),
        ...(borderColor ? { borderColor, borderWidth } : {}),
        ...(borderRadius ? { borderRadius } : {}),
        verticalAlign,
        paragraphs,
      });
    } else if (node.localName === "pic") {
      const spPr = firstChild(node, "spPr");
      const t = parseTransform(spPr ? firstChild(spPr, "xfrm") : undefined);
      const blipFill = firstChild(node, "blipFill");
      const blip = blipFill ? firstChild(blipFill, "blip") : undefined;
      const embedId = blip?.getAttribute("r:embed") ?? blip?.getAttribute("embed");
      if (!t || !embedId || !rels.has(embedId)) continue;
      const imgPath = resolveRelPath(slidePartPath, rels.get(embedId)!.target);
      const src = await loadImageDataUrl(zip, budget, imageCache, imgPath);
      if (!src) continue;
      const box = mapToSlidePercent(t, slideW, slideH, group);
      const nvPicPr = firstChild(node, "nvPicPr");
      const cNvPr = nvPicPr ? firstChild(nvPicPr, "cNvPr") : undefined;
      const alt = cNvPr?.getAttribute("descr") || cNvPr?.getAttribute("name") || undefined;
      elements.push({ kind: "image", ...box, src, ...(alt ? { alt } : {}) });
    } else if (node.localName === "graphicFrame") {
      const t = parseTransform(firstChild(node, "xfrm"));
      const tbl = findFirstDescendant(node, "tbl");
      if (!t || !tbl) continue;
      const box = mapToSlidePercent(t, slideW, slideH, group);
      const rows = directChildren(tbl, "tr").map((tr) => ({
        cells: directChildren(tr, "tc").map((tc) => {
          const tcPr = firstChild(tc, "tcPr");
          const fillColor = resolveSolidFill(tcPr, theme);
          const paragraphs = parseParagraphs(firstChild(tc, "txBody"), theme);
          return { paragraphs, ...(fillColor ? { fillColor } : {}) };
        }),
      }));
      if (rows.length > 0) {
        elements.push({ kind: "table", ...box, rows });
      }
    } else if (node.localName === "grpSp") {
      const grpSpPr = firstChild(node, "grpSpPr");
      const xfrm = grpSpPr ? firstChild(grpSpPr, "xfrm") : undefined;
      const off = parseTransform(xfrm);
      const chOffEl = xfrm ? firstChild(xfrm, "chOff") : undefined;
      const chExtEl = xfrm ? firstChild(xfrm, "chExt") : undefined;
      if (off && chOffEl && chExtEl) {
        const chOff: Transform = {
          x: Number(chOffEl.getAttribute("x") ?? "0"),
          y: Number(chOffEl.getAttribute("y") ?? "0"),
          cx: Number(chExtEl.getAttribute("cx") ?? String(off.cx)),
          cy: Number(chExtEl.getAttribute("cy") ?? String(off.cy)),
        };
        await parseShapeTree(node, slidePartPath, rels, zip, budget, imageCache, theme, slideW, slideH, elements, {
          off,
          chOff,
        });
      }
    }
  }
}

/** Parses a .pptx archive into ordered slides with positioned shapes, text, tables, and images. */
export async function parsePptx(data: ArrayBuffer, limits: PptxLimits = {}): Promise<Slide[]> {
  const { maxSlides = MAX_PPTX_SLIDES, maxUncompressedBytes = MAX_PPTX_UNCOMPRESSED_BYTES } = limits;
  let zip: JSZip;
  try {
    zip = await JSZip.loadAsync(data);
  } catch (err) {
    throw new Error(`Could not read presentation: ${(err as Error).message}`);
  }

  const budget = new ByteBudget(maxUncompressedBytes);
  let slideWidthEmu = DEFAULT_WIDTH_EMU;
  let slideHeightEmu = DEFAULT_HEIGHT_EMU;
  let orderedSlidePaths: string[] = [];

  const presFile = zip.file("ppt/presentation.xml");
  if (presFile) {
    const presDoc = parseXml(await budget.read(presFile, "string"));
    const sldSz = firstChild(presDoc.documentElement, "sldSz");
    const cx = Number(sldSz?.getAttribute("cx") ?? "NaN");
    const cy = Number(sldSz?.getAttribute("cy") ?? "NaN");
    if (!Number.isNaN(cx) && cx > 0 && !Number.isNaN(cy) && cy > 0) {
      slideWidthEmu = cx;
      slideHeightEmu = cy;
    }
    const presRelsFile = zip.file("ppt/_rels/presentation.xml.rels");
    if (presRelsFile) {
      const presRels = parseRels(await budget.read(presRelsFile, "string"));
      const sldIdLst = firstChild(presDoc.documentElement, "sldIdLst");
      if (sldIdLst) {
        for (const sldId of directChildren(sldIdLst, "sldId")) {
          const rId = sldId.getAttribute("r:id") ?? sldId.getAttribute("id") ?? "";
          const target = presRels.get(rId)?.target;
          if (target) orderedSlidePaths.push(resolveRelPath("ppt/presentation.xml", target));
        }
      }
    }
  }

  if (orderedSlidePaths.length === 0) {
    orderedSlidePaths = Object.keys(zip.files)
      .map((name) => ({ name, num: SLIDE_PATH.exec(name)?.[1] }))
      .filter((x): x is { name: string; num: string } => x.num !== undefined)
      .sort((a, b) => Number(a.num) - Number(b.num))
      .map((x) => x.name);
  }

  if (orderedSlidePaths.length === 0) throw new Error("Could not read presentation: no slides found");
  if (orderedSlidePaths.length > maxSlides) {
    throw new Error(`Could not read presentation: too many slides (${orderedSlidePaths.length}, maximum ${maxSlides})`);
  }

  const themeFile = zip.file("ppt/theme/theme1.xml") ?? Object.values(zip.files).find((f) => /^ppt\/theme\/theme\d+\.xml$/.test(f.name));
  const theme = themeFile ? parseThemeColors(await budget.read(themeFile, "string")) : parseThemeColors("<a:theme/>");

  const width = Math.round(slideWidthEmu / EMU_PER_PX);
  const height = Math.round(slideHeightEmu / EMU_PER_PX);
  const imageCache = new Map<string, string>();
  const slides: Slide[] = [];

  for (const slidePath of orderedSlidePaths) {
    const slideFile = zip.file(slidePath);
    if (!slideFile) continue;
    const xml = await budget.read(slideFile, "string");
    const slideDoc = parseXml(xml);
    const relsFile = zip.file(relsPathFor(slidePath));
    const relsXml = relsFile ? await budget.read(relsFile, "string") : "";
    const rels = relsXml ? parseRels(relsXml) : new Map<string, { type: string; target: string }>();

    // Backward-compatible flat images list when slide has no <p:pic> elements (e.g. minimal fixtures).
    const hasPicNodes = slideDoc.getElementsByTagName("p:pic").length > 0 || findFirstDescendant(slideDoc.documentElement, "pic") !== undefined;
    const images: string[] = [];
    if (!hasPicNodes && relsXml) {
      for (const target of imageTargetsOf(relsXml)) {
        const imgPath = resolveRelPath(slidePath, target);
        const url = await loadImageDataUrl(zip, budget, imageCache, imgPath);
        if (url !== undefined) images.push(url);
      }
    }

    // Resolve background from slide -> layout -> master
    let bg = await extractBackground(slideDoc, slidePath, rels, zip, budget, imageCache, theme);
    if (!bg.backgroundColor && !bg.backgroundImage) {
      const layoutRel = Array.from(rels.values()).find((r) => r.type.endsWith(SLIDE_LAYOUT_REL_TYPE));
      if (layoutRel) {
        const layoutPath = resolveRelPath(slidePath, layoutRel.target);
        const layoutFile = zip.file(layoutPath);
        if (layoutFile) {
          const layoutDoc = parseXml(await budget.read(layoutFile, "string"));
          const layoutRelsFile = zip.file(relsPathFor(layoutPath));
          const layoutRels = layoutRelsFile ? parseRels(await budget.read(layoutRelsFile, "string")) : new Map();
          bg = await extractBackground(layoutDoc, layoutPath, layoutRels, zip, budget, imageCache, theme);
          if (!bg.backgroundColor && !bg.backgroundImage) {
            const masterRel = Array.from(layoutRels.values()).find((r) => r.type.endsWith(SLIDE_MASTER_REL_TYPE));
            if (masterRel) {
              const masterPath = resolveRelPath(layoutPath, masterRel.target);
              const masterFile = zip.file(masterPath);
              if (masterFile) {
                const masterDoc = parseXml(await budget.read(masterFile, "string"));
                const masterRelsFile = zip.file(relsPathFor(masterPath));
                const masterRels = masterRelsFile ? parseRels(await budget.read(masterRelsFile, "string")) : new Map();
                bg = await extractBackground(masterDoc, masterPath, masterRels, zip, budget, imageCache, theme);
              }
            }
          }
        }
      }
    }

    const elements: SlideElement[] = [];
    const cSld = firstChild(slideDoc.documentElement, "cSld");
    const spTree = cSld ? firstChild(cSld, "spTree") : undefined;
    if (spTree) {
      await parseShapeTree(spTree, slidePath, rels, zip, budget, imageCache, theme, slideWidthEmu, slideHeightEmu, elements);
    }

    for (const el of elements) {
      if (el.kind === "image") images.push(el.src);
    }

    slides.push({
      paragraphs: collectParagraphStrings(xml),
      images,
      width,
      height,
      ...(bg.backgroundColor ? { backgroundColor: bg.backgroundColor } : {}),
      ...(bg.backgroundImage ? { backgroundImage: bg.backgroundImage } : {}),
      ...(elements.length > 0 ? { elements } : {}),
    });
  }

  return slides;
}
