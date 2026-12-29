import JSZip from "jszip";
import type { ArrowEndType, Slide, SlideElement, SlideParagraph, SlideTextRun } from "../types";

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

interface ThemeInfo {
  colors: ThemeColors;
  majorFont?: string;
  minorFont?: string;
}

interface Transform {
  x: number;
  y: number;
  cx: number;
  cy: number;
  rotDeg?: number;
  flipH?: boolean;
  flipV?: boolean;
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

function resolveFill(
  el: Element | undefined,
  theme: ThemeColors,
): { fillColor?: string; fillGradient?: string } {
  if (!el || firstChild(el, "noFill")) return {};
  const solid = resolveSolidFill(el, theme);
  if (solid) return { fillColor: solid };
  const gradFill = firstChild(el, "gradFill");
  if (gradFill) {
    const gsLst = firstChild(gradFill, "gsLst");
    const stops: Array<{ pos: number; color: string }> = [];
    if (gsLst) {
      for (const gs of directChildren(gsLst, "gs")) {
        const color = resolveColorElement(gs, theme);
        const pos = Number(gs.getAttribute("pos") ?? "0") / 1000;
        if (color) stops.push({ pos: Math.max(0, Math.min(100, pos)), color });
      }
    }
    if (stops.length >= 2) {
      stops.sort((a, b) => a.pos - b.pos);
      const lin = firstChild(gradFill, "lin");
      const angRaw = lin?.getAttribute("ang");
      const angDeg = angRaw ? Math.round((Number(angRaw) / 60000 + 90) % 360) : 180;
      const stopStr = stops.map((s) => `${s.color} ${s.pos.toFixed(1)}%`).join(", ");
      return {
        fillColor: stops[0].color,
        fillGradient: `linear-gradient(${angDeg}deg, ${stopStr})`,
      };
    }
    if (stops.length === 1) return { fillColor: stops[0].color };
  }
  return {};
}

function parseThemeInfo(themeXml: string): ThemeInfo {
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

  const fontScheme = findFirstDescendant(doc.documentElement, "fontScheme");
  const majorFont = fontScheme
    ? firstChild(firstChild(fontScheme, "majorFont") ?? fontScheme, "latin")?.getAttribute("typeface") || undefined
    : undefined;
  const minorFont = fontScheme
    ? firstChild(firstChild(fontScheme, "minorFont") ?? fontScheme, "latin")?.getAttribute("typeface") || undefined
    : undefined;

  return { colors, majorFont, minorFont };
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
  const rotAttr = xfrmEl.getAttribute("rot");
  const rotDeg = rotAttr ? Number(rotAttr) / 60000 : undefined;
  const flipH = xfrmEl.getAttribute("flipH") === "1" || xfrmEl.getAttribute("flipH") === "true";
  const flipV = xfrmEl.getAttribute("flipV") === "1" || xfrmEl.getAttribute("flipV") === "true";
  return {
    x,
    y,
    cx,
    cy,
    ...(rotDeg && !Number.isNaN(rotDeg) ? { rotDeg } : {}),
    ...(flipH ? { flipH: true } : {}),
    ...(flipV ? { flipV: true } : {}),
  };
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

interface PlaceholderInfo {
  xfrm?: Transform;
  spPr?: Element;
  lstStyle?: Element;
  style?: Element;
}

interface MasterTxStyles {
  titleStyle?: Element;
  bodyStyle?: Element;
  otherStyle?: Element;
}

interface PlaceholderContext {
  layoutPlaceholders: Map<string, PlaceholderInfo>;
  masterPlaceholders: Map<string, PlaceholderInfo>;
  masterTxStyles: MasterTxStyles;
}

interface ShapeStyleDefaults {
  fillColor?: string;
  lnColor?: string;
  fontColor?: string;
  fontFamily?: string;
}

function resolveTypeface(raw: string | undefined, themeInfo: ThemeInfo): string | undefined {
  if (!raw) return undefined;
  if (raw === "+mj-lt") return themeInfo.majorFont;
  if (raw === "+mn-lt") return themeInfo.minorFont;
  return raw;
}

function readRPrAttrs(
  rPr: Element | undefined,
  themeInfo: ThemeInfo,
): {
  bold?: boolean;
  italic?: boolean;
  underline?: boolean;
  strike?: boolean;
  fontSizePt?: number;
  fontFamily?: string;
  color?: string;
} {
  if (!rPr) return {};
  const bAttr = rPr.getAttribute("b");
  const iAttr = rPr.getAttribute("i");
  const uAttr = rPr.getAttribute("u");
  const strikeAttr = rPr.getAttribute("strike");
  const szRaw = rPr.getAttribute("sz");
  const fontSizePt = szRaw ? Number(szRaw) / 100 : undefined;
  const latin = firstChild(rPr, "latin");
  const ea = firstChild(rPr, "ea");
  const fontFamily = resolveTypeface(latin?.getAttribute("typeface") || ea?.getAttribute("typeface") || undefined, themeInfo);
  const color = resolveSolidFill(rPr, themeInfo.colors);
  return {
    ...(bAttr !== null ? { bold: bAttr === "1" || bAttr === "true" } : {}),
    ...(iAttr !== null ? { italic: iAttr === "1" || iAttr === "true" } : {}),
    ...(uAttr !== null ? { underline: uAttr !== "none" } : {}),
    ...(strikeAttr !== null ? { strike: strikeAttr !== "noStrike" } : {}),
    ...(fontSizePt && !Number.isNaN(fontSizePt) ? { fontSizePt } : {}),
    ...(fontFamily ? { fontFamily } : {}),
    ...(color ? { color } : {}),
  };
}

function lookupLevelPPr(lstStyle: Element | undefined, lvl: number): Element | undefined {
  if (!lstStyle) return undefined;
  return firstChild(lstStyle, `lvl${lvl + 1}pPr`) ?? firstChild(lstStyle, "defPPr");
}

function extractPlaceholders(doc: Document | undefined): Map<string, PlaceholderInfo> {
  const map = new Map<string, PlaceholderInfo>();
  if (!doc) return map;
  const cSld = firstChild(doc.documentElement, "cSld");
  const spTree = cSld ? firstChild(cSld, "spTree") : undefined;
  if (!spTree) return map;
  for (const sp of directChildren(spTree, "sp")) {
    const nvSpPr = firstChild(sp, "nvSpPr");
    const nvPr = nvSpPr ? firstChild(nvSpPr, "nvPr") : undefined;
    const ph = nvPr ? firstChild(nvPr, "ph") : undefined;
    if (!ph) continue;
    const phType = ph.getAttribute("type") ?? "";
    const phIdx = ph.getAttribute("idx") ?? "";
    const spPr = firstChild(sp, "spPr");
    const xfrm = spPr ? parseTransform(firstChild(spPr, "xfrm")) : undefined;
    const txBody = firstChild(sp, "txBody");
    const lstStyle = txBody ? firstChild(txBody, "lstStyle") : undefined;
    const style = firstChild(sp, "style");
    const info: PlaceholderInfo = { xfrm, spPr, lstStyle, style };
    if (phType && phIdx) map.set(`${phType}:${phIdx}`, info);
    if (phType && !map.has(phType)) map.set(phType, info);
    if (phIdx && !map.has(`idx:${phIdx}`)) map.set(`idx:${phIdx}`, info);
  }
  return map;
}

function extractMasterTxStyles(masterDoc: Document | undefined): MasterTxStyles {
  if (!masterDoc) return {};
  const txStyles = firstChild(masterDoc.documentElement, "txStyles");
  if (!txStyles) return {};
  return {
    titleStyle: firstChild(txStyles, "titleStyle"),
    bodyStyle: firstChild(txStyles, "bodyStyle"),
    otherStyle: firstChild(txStyles, "otherStyle"),
  };
}

function findPlaceholderInfo(
  phType: string,
  phIdx: string,
  map: Map<string, PlaceholderInfo>,
): PlaceholderInfo | undefined {
  if (phType && phIdx && map.has(`${phType}:${phIdx}`)) return map.get(`${phType}:${phIdx}`);
  if (phType && map.has(phType)) return map.get(phType);
  if (phIdx && map.has(`idx:${phIdx}`)) return map.get(`idx:${phIdx}`);
  return undefined;
}

function parseShapeStyle(styleEl: Element | undefined, themeInfo: ThemeInfo): ShapeStyleDefaults {
  if (!styleEl) return {};
  const fillRef = firstChild(styleEl, "fillRef");
  const lnRef = firstChild(styleEl, "lnRef");
  const fontRef = firstChild(styleEl, "fontRef");
  const fillColor =
    fillRef && fillRef.getAttribute("idx") !== "0" ? resolveColorElement(fillRef, themeInfo.colors) : undefined;
  const lnColor =
    lnRef && lnRef.getAttribute("idx") !== "0" ? resolveColorElement(lnRef, themeInfo.colors) : undefined;
  const fontColor = fontRef ? resolveColorElement(fontRef, themeInfo.colors) : undefined;
  const fontIdx = fontRef?.getAttribute("idx");
  const fontFamily =
    fontIdx === "major" ? themeInfo.majorFont : fontIdx === "minor" ? themeInfo.minorFont : undefined;
  return { fillColor, lnColor, fontColor, fontFamily };
}

function parseParagraphs(
  txBody: Element | undefined,
  themeInfo: ThemeInfo,
  shapeStyle?: ShapeStyleDefaults,
  lstStyles: Array<Element | undefined> = [],
): SlideParagraph[] {
  if (!txBody) return [];
  const bodyLstStyle = firstChild(txBody, "lstStyle");
  const allLstStyles = [bodyLstStyle, ...lstStyles];
  const paragraphs: SlideParagraph[] = [];
  let autoNumCounter = 0;

  for (const pEl of directChildren(txBody, "p")) {
    const pPr = firstChild(pEl, "pPr");
    const lvl = Math.max(0, Math.min(8, Number(pPr?.getAttribute("lvl") ?? "0") || 0));
    const inheritedPPrs = allLstStyles.map((ls) => lookupLevelPPr(ls, lvl));
    const pPrChain = [pPr, ...inheritedPPrs];

    let algnAttr: string | null = null;
    for (const candidate of pPrChain) {
      const a = candidate?.getAttribute("algn");
      if (a) {
        algnAttr = a;
        break;
      }
    }
    const align: SlideParagraph["align"] =
      algnAttr === "ctr" ? "center" : algnAttr === "r" ? "right" : algnAttr === "just" ? "justify" : "left";

    const buNone = Boolean(pPr && firstChild(pPr, "buNone"));
    let bulletChar: string | undefined;
    let hasBullet = false;
    if (!buNone) {
      for (const candidate of pPrChain) {
        if (!candidate) continue;
        if (firstChild(candidate, "buNone")) break;
        const buChar = firstChild(candidate, "buChar");
        if (buChar) {
          hasBullet = true;
          bulletChar = buChar.getAttribute("char") || "•";
          break;
        }
        const buAutoNum = firstChild(candidate, "buAutoNum");
        if (buAutoNum) {
          hasBullet = true;
          autoNumCounter += 1;
          bulletChar = `${autoNumCounter}.`;
          break;
        }
      }
    }

    const spcBefPts = firstChild(pPr ?? txBody, "spcBef")?.firstElementChild;
    const spaceBeforePt =
      pPr && spcBefPts?.localName === "spcPts" && spcBefPts.getAttribute("val")
        ? Number(spcBefPts.getAttribute("val")) / 100
        : undefined;
    const spcAftPts = firstChild(pPr ?? txBody, "spcAft")?.firstElementChild;
    const spaceAfterPt =
      pPr && spcAftPts?.localName === "spcPts" && spcAftPts.getAttribute("val")
        ? Number(spcAftPts.getAttribute("val")) / 100
        : undefined;

    const defRPrChain = pPrChain.map((candidate) => (candidate ? firstChild(candidate, "defRPr") : undefined));

    const runs: SlideTextRun[] = [];
    for (let i = 0; i < pEl.children.length; i++) {
      const child = pEl.children[i];
      if (child.localName === "r" || child.localName === "fld") {
        const tEl = firstChild(child, "t");
        const text = tEl?.textContent ?? "";
        if (!text) continue;
        const rPr = firstChild(child, "rPr");
        let merged: ReturnType<typeof readRPrAttrs> = {
          ...(shapeStyle?.fontColor ? { color: shapeStyle.fontColor } : {}),
          ...(shapeStyle?.fontFamily ? { fontFamily: shapeStyle.fontFamily } : {}),
        };
        for (let c = defRPrChain.length - 1; c >= 0; c--) {
          merged = { ...merged, ...readRPrAttrs(defRPrChain[c], themeInfo) };
        }
        merged = { ...merged, ...readRPrAttrs(rPr, themeInfo) };

        runs.push({
          text,
          ...(merged.bold ? { bold: true } : {}),
          ...(merged.italic ? { italic: true } : {}),
          ...(merged.underline ? { underline: true } : {}),
          ...(merged.strike ? { strike: true } : {}),
          ...(merged.fontSizePt ? { fontSizePt: merged.fontSizePt } : {}),
          ...(merged.fontFamily ? { fontFamily: merged.fontFamily } : {}),
          ...(merged.color ? { color: merged.color } : {}),
        });
      } else if (child.localName === "br") {
        runs.push({ text: "\n" });
      }
    }
    if (runs.length > 0) {
      paragraphs.push({
        align,
        ...(hasBullet ? { bullet: true } : {}),
        ...(bulletChar ? { bulletChar } : {}),
        ...(lvl > 0 ? { level: lvl } : {}),
        ...(spaceBeforePt ? { spaceBeforePt } : {}),
        ...(spaceAfterPt ? { spaceAfterPt } : {}),
        runs,
      });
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

function parseArrowEnd(el: Element | undefined): ArrowEndType | undefined {
  const t = el?.getAttribute("type");
  if (!t || t === "none") return undefined;
  if (t === "triangle" || t === "stealth" || t === "arrow" || t === "diamond" || t === "oval") return t;
  return "triangle";
}

function parseDashStyle(ln: Element | undefined): "solid" | "dash" | "dot" | "dashDot" | undefined {
  const prstDash = ln ? firstChild(ln, "prstDash")?.getAttribute("val") : undefined;
  if (!prstDash || prstDash === "solid") return undefined;
  if (prstDash.includes("dashDot") || prstDash === "lgDashDot") return "dashDot";
  if (prstDash.includes("dot") || prstDash === "sysDot") return "dot";
  return "dash";
}

function mapToSlidePixels(
  t: Transform,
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
    x: x / EMU_PER_PX,
    y: y / EMU_PER_PX,
    w: cx / EMU_PER_PX,
    h: cy / EMU_PER_PX,
  };
}

function buildConnectorElement(
  t: Transform,
  prstGeom: string | undefined,
  ln: Element | undefined,
  styleDefaults: ShapeStyleDefaults,
  themeInfo: ThemeInfo,
  group?: { off: Transform; chOff: Transform },
): SlideElement | undefined {
  if (ln && firstChild(ln, "noFill")) return undefined;
  const strokeColor = resolveSolidFill(ln, themeInfo.colors) ?? styleDefaults.lnColor ?? "#1F2937";
  const wEmu = ln?.getAttribute("w") ? Number(ln.getAttribute("w")) : 0;
  const strokeWidth = wEmu > 0 ? Math.max(1, Number((wEmu / EMU_PER_PX).toFixed(2))) : 1.5;
  const dashStyle = parseDashStyle(ln);
  const headEnd = parseArrowEnd(ln ? firstChild(ln, "headEnd") : undefined);
  const tailEnd = parseArrowEnd(ln ? firstChild(ln, "tailEnd") : undefined);

  const px = mapToSlidePixels(t, group);
  const x1 = t.flipH ? px.x + px.w : px.x;
  const y1 = t.flipV ? px.y + px.h : px.y;
  const x2 = t.flipH ? px.x : px.x + px.w;
  const y2 = t.flipV ? px.y : px.y + px.h;

  let points: Array<{ x: number; y: number }> | undefined;
  if (prstGeom === "bentConnector2") {
    points = [
      { x: x1, y: y1 },
      { x: x2, y: y1 },
      { x: x2, y: y2 },
    ];
  } else if (prstGeom?.startsWith("bentConnector")) {
    const midX = (x1 + x2) / 2;
    points = [
      { x: x1, y: y1 },
      { x: midX, y: y1 },
      { x: midX, y: y2 },
      { x: x2, y: y2 },
    ];
  }

  return {
    kind: "connector",
    x1,
    y1,
    x2,
    y2,
    ...(points ? { points } : {}),
    strokeColor,
    strokeWidth,
    ...(dashStyle ? { dashStyle } : {}),
    ...(headEnd ? { headEnd } : {}),
    ...(tailEnd ? { tailEnd } : {}),
  };
}

async function parseShapeTree(
  spTree: Element,
  slidePartPath: string,
  rels: Map<string, { type: string; target: string }>,
  zip: JSZip,
  budget: ByteBudget,
  imageCache: Map<string, string>,
  themeInfo: ThemeInfo,
  phCtx: PlaceholderContext,
  slideW: number,
  slideH: number,
  elements: SlideElement[],
  group?: { off: Transform; chOff: Transform },
): Promise<void> {
  const theme = themeInfo.colors;
  for (let i = 0; i < spTree.children.length; i++) {
    const node = spTree.children[i];
    if (node.localName === "cxnSp") {
      const spPr = firstChild(node, "spPr");
      const t = parseTransform(spPr ? firstChild(spPr, "xfrm") : undefined);
      if (!t || t.cx < 0 || t.cy < 0 || (t.cx === 0 && t.cy === 0)) continue;
      const prstGeom = spPr ? firstChild(spPr, "prstGeom")?.getAttribute("prst") ?? undefined : undefined;
      const ln = spPr ? firstChild(spPr, "ln") : undefined;
      const styleDefaults = parseShapeStyle(firstChild(node, "style"), themeInfo);
      const conn = buildConnectorElement(t, prstGeom, ln, styleDefaults, themeInfo, group);
      if (conn) elements.push(conn);
    } else if (node.localName === "sp") {
      const nvSpPr = firstChild(node, "nvSpPr");
      const nvPr = nvSpPr ? firstChild(nvSpPr, "nvPr") : undefined;
      const ph = nvPr ? firstChild(nvPr, "ph") : undefined;
      const phType = ph?.getAttribute("type") ?? "";
      const phIdx = ph?.getAttribute("idx") ?? "";
      const layoutPh = ph ? findPlaceholderInfo(phType, phIdx, phCtx.layoutPlaceholders) : undefined;
      const masterPh = ph ? findPlaceholderInfo(phType, phIdx, phCtx.masterPlaceholders) : undefined;

      const spPr = firstChild(node, "spPr");
      const xfrm = spPr ? firstChild(spPr, "xfrm") : undefined;
      const t = parseTransform(xfrm) ?? layoutPh?.xfrm ?? masterPh?.xfrm;
      if (!t || t.cx < 0 || t.cy < 0 || (t.cx === 0 && t.cy === 0)) continue;

      const prstGeom =
        (spPr ? firstChild(spPr, "prstGeom")?.getAttribute("prst") : undefined) ??
        (layoutPh?.spPr ? firstChild(layoutPh.spPr, "prstGeom")?.getAttribute("prst") : undefined) ??
        undefined;
      const styleDefaults = parseShapeStyle(
        firstChild(node, "style") ?? layoutPh?.style ?? masterPh?.style,
        themeInfo,
      );
      const ln = spPr ? firstChild(spPr, "ln") : undefined;

      if (prstGeom === "line" || prstGeom === "straightConnector1") {
        const conn = buildConnectorElement(t, prstGeom, ln, styleDefaults, themeInfo, group);
        if (conn) elements.push(conn);
        continue;
      }
      if (t.cx === 0 || t.cy === 0) continue;

      const box = mapToSlidePercent(t, slideW, slideH, group);

      let { fillColor, fillGradient } = resolveFill(spPr, theme);
      if (!fillColor && !fillGradient && !(spPr && firstChild(spPr, "noFill"))) {
        const phFill = resolveFill(layoutPh?.spPr ?? masterPh?.spPr, theme);
        fillColor = phFill.fillColor ?? styleDefaults.fillColor;
        fillGradient = phFill.fillGradient;
      }

      const lnNoFill = Boolean(ln && firstChild(ln, "noFill"));
      const borderColor = lnNoFill ? undefined : resolveSolidFill(ln, theme) ?? styleDefaults.lnColor;
      const borderWidthEmu = ln?.getAttribute("w") ? Number(ln.getAttribute("w")) : 0;
      const borderWidth =
        borderWidthEmu > 0 ? Math.max(1, Math.round(borderWidthEmu / EMU_PER_PX)) : borderColor ? 1 : undefined;
      const borderRadius = prstGeom === "ellipse" ? "50%" : prstGeom === "roundRect" ? "8px" : undefined;

      const txBody = firstChild(node, "txBody");
      const bodyPr = txBody ? firstChild(txBody, "bodyPr") : undefined;
      const anchor = bodyPr?.getAttribute("anchor");
      const verticalAlign = anchor === "ctr" ? "middle" : anchor === "b" ? "bottom" : "top";
      const noWrap = bodyPr?.getAttribute("wrap") === "none";

      const emuPad = (attr: string, defPx: number) => {
        const raw = bodyPr?.getAttribute(attr);
        if (raw === null || raw === undefined) return defPx;
        const n = Number(raw);
        return Number.isNaN(n) ? defPx : Math.max(0, Math.round(n / EMU_PER_PX));
      };
      const paddingPx = bodyPr
        ? {
            top: emuPad("tIns", 5),
            right: emuPad("rIns", 10),
            bottom: emuPad("bIns", 5),
            left: emuPad("lIns", 10),
          }
        : undefined;

      const masterTxStyle =
        phType === "title" || phType === "ctrTitle"
          ? phCtx.masterTxStyles.titleStyle
          : phType === "body" || phType === "subTitle"
            ? phCtx.masterTxStyles.bodyStyle
            : ph
              ? phCtx.masterTxStyles.otherStyle
              : undefined;

      const paragraphs = parseParagraphs(txBody, themeInfo, styleDefaults, [
        layoutPh?.lstStyle,
        masterPh?.lstStyle,
        masterTxStyle,
      ]);

      if (!fillColor && !fillGradient && !borderColor && paragraphs.length === 0) continue;
      elements.push({
        kind: "shape",
        ...box,
        ...(prstGeom ? { shapeType: prstGeom } : {}),
        ...(fillColor ? { fillColor } : {}),
        ...(fillGradient ? { fillGradient } : {}),
        ...(borderColor ? { borderColor, borderWidth } : {}),
        ...(borderRadius ? { borderRadius } : {}),
        ...(t.rotDeg ? { rotationDeg: t.rotDeg } : {}),
        ...(t.flipH ? { flipH: true } : {}),
        ...(t.flipV ? { flipV: true } : {}),
        ...(paddingPx ? { paddingPx } : {}),
        ...(noWrap ? { noWrap: true } : {}),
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
          const paragraphs = parseParagraphs(firstChild(tc, "txBody"), themeInfo);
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
        await parseShapeTree(
          node,
          slidePartPath,
          rels,
          zip,
          budget,
          imageCache,
          themeInfo,
          phCtx,
          slideW,
          slideH,
          elements,
          { off, chOff },
        );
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
    throw new Error(`Could not read presentation: ${(err as Error).message}`, { cause: err });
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
  const themeInfo = themeFile ? parseThemeInfo(await budget.read(themeFile, "string")) : parseThemeInfo("<a:theme/>");
  const theme = themeInfo.colors;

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

    // Resolve layout, master, and background (slide -> layout -> master)
    let layoutDoc: Document | undefined;
    let masterDoc: Document | undefined;
    const layoutRel = Array.from(rels.values()).find((r) => r.type.endsWith(SLIDE_LAYOUT_REL_TYPE));
    if (layoutRel) {
      const layoutPath = resolveRelPath(slidePath, layoutRel.target);
      const layoutFile = zip.file(layoutPath);
      if (layoutFile) {
        layoutDoc = parseXml(await budget.read(layoutFile, "string"));
        const layoutRelsFile = zip.file(relsPathFor(layoutPath));
        const layoutRels = layoutRelsFile ? parseRels(await budget.read(layoutRelsFile, "string")) : new Map();
        const masterRel = Array.from(layoutRels.values()).find((r) => r.type.endsWith(SLIDE_MASTER_REL_TYPE));
        if (masterRel) {
          const masterPath = resolveRelPath(layoutPath, masterRel.target);
          const masterFile = zip.file(masterPath);
          if (masterFile) {
            masterDoc = parseXml(await budget.read(masterFile, "string"));
          }
        }
      }
    }

    let bg = await extractBackground(slideDoc, slidePath, rels, zip, budget, imageCache, theme);
    if (!bg.backgroundColor && !bg.backgroundImage && layoutDoc && layoutRel) {
      const layoutPath = resolveRelPath(slidePath, layoutRel.target);
      const layoutRelsFile = zip.file(relsPathFor(layoutPath));
      const layoutRels = layoutRelsFile ? parseRels(await budget.read(layoutRelsFile, "string")) : new Map();
      bg = await extractBackground(layoutDoc, layoutPath, layoutRels, zip, budget, imageCache, theme);
      if (!bg.backgroundColor && !bg.backgroundImage && masterDoc) {
        const masterRel = Array.from(layoutRels.values()).find((r) => r.type.endsWith(SLIDE_MASTER_REL_TYPE));
        if (masterRel) {
          const masterPath = resolveRelPath(layoutPath, masterRel.target);
          const masterRelsFile = zip.file(relsPathFor(masterPath));
          const masterRels = masterRelsFile ? parseRels(await budget.read(masterRelsFile, "string")) : new Map();
          bg = await extractBackground(masterDoc, masterPath, masterRels, zip, budget, imageCache, theme);
        }
      }
    }

    const phCtx: PlaceholderContext = {
      layoutPlaceholders: extractPlaceholders(layoutDoc),
      masterPlaceholders: extractPlaceholders(masterDoc),
      masterTxStyles: extractMasterTxStyles(masterDoc),
    };

    const elements: SlideElement[] = [];
    const cSld = firstChild(slideDoc.documentElement, "cSld");
    const spTree = cSld ? firstChild(cSld, "spTree") : undefined;
    if (spTree) {
      await parseShapeTree(
        spTree,
        slidePath,
        rels,
        zip,
        budget,
        imageCache,
        themeInfo,
        phCtx,
        slideWidthEmu,
        slideHeightEmu,
        elements,
      );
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
