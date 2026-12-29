import { layout } from "dagre-d3-es/src/dagre/index.js";
import { Graph } from "dagre-d3-es/src/graphlib/index.js";

export type GraphRankDir = "TB" | "LR" | "BT" | "RL";

export interface GraphNodeSpec {
  id: string;
  label: string;
  shape?: "rect" | "rounded" | "circle" | "diamond";
}

export interface GraphEdgeSpec {
  from: string;
  to: string;
  label?: string;
  directed: boolean;
  bidirectional?: boolean;
}

export interface GraphSpec {
  rankdir: GraphRankDir;
  nodes: GraphNodeSpec[];
  edges: GraphEdgeSpec[];
}

function escapeXml(raw: string): string {
  return raw
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function measureBox(label: string, shape?: GraphNodeSpec["shape"]): { width: number; height: number } {
  const lines = label.split("\n");
  const maxChars = lines.reduce((m, l) => Math.max(m, l.length), 1);
  const width = Math.max(76, Math.min(280, maxChars * 8.2 + 28));
  const height = Math.max(36, lines.length * 18 + 18);
  if (shape === "circle") {
    const size = Math.max(width, height, 48);
    return { width: size, height: size };
  }
  if (shape === "diamond") {
    return { width: width + 24, height: height + 16 };
  }
  return { width, height };
}

function buildPolylinePath(points: Array<{ x: number; y: number }>): string {
  if (points.length === 0) return "";
  return points
    .map((p, idx) => `${idx === 0 ? "M" : "L"}${p.x.toFixed(1)},${p.y.toFixed(1)}`)
    .join(" ");
}

/** Lays out a GraphSpec via Dagre and renders a theme-aware SVG string (no eval, no WASM). */
export function renderGraphSpecToSvg(spec: GraphSpec, isDark: boolean): string {
  if (spec.nodes.length === 0) {
    throw new Error("Diagram has no nodes to render.");
  }

  const g = new Graph({ multigraph: true });
  g.setGraph({
    rankdir: spec.rankdir,
    nodesep: 38,
    ranksep: 52,
    marginx: 20,
    marginy: 20,
  });
  g.setDefaultEdgeLabel(() => ({}));

  const nodeMap = new Map<string, GraphNodeSpec>();
  for (const node of spec.nodes) {
    nodeMap.set(node.id, node);
    const { width, height } = measureBox(node.label, node.shape);
    g.setNode(node.id, { label: node.label, width, height });
  }

  spec.edges.forEach((edge, idx) => {
    const labelWidth = edge.label ? Math.max(24, edge.label.length * 7.5 + 12) : 0;
    const labelHeight = edge.label ? 20 : 0;
    g.setEdge(
      edge.from,
      edge.to,
      {
        label: edge.label ?? "",
        width: labelWidth,
        height: labelHeight,
        labelpos: "c",
      },
      `e${idx}`,
    );
  });

  layout(g);

  const nodeStroke = isDark ? "#7d8590" : "#64748b";
  const nodeFill = isDark ? "#21252b" : "#f8fafc";
  const textColor = isDark ? "#e6edf3" : "#0f172a";
  const mutedText = isDark ? "#c8d1dc" : "#334155";
  const edgeStroke = isDark ? "#8b949e" : "#475569";
  const labelBg = isDark ? "#181a1f" : "#ffffff";

  let minX = Number.POSITIVE_INFINITY;
  let minY = Number.POSITIVE_INFINITY;
  let maxX = Number.NEGATIVE_INFINITY;
  let maxY = Number.NEGATIVE_INFINITY;

  const includePoint = (x: number, y: number) => {
    if (x < minX) minX = x;
    if (y < minY) minY = y;
    if (x > maxX) maxX = x;
    if (y > maxY) maxY = y;
  };

  const nodeSvgParts: string[] = [];
  for (const id of g.nodes()) {
    const pos = g.node(id);
    const meta = nodeMap.get(id);
    const x = pos.x - pos.width / 2;
    const y = pos.y - pos.height / 2;
    includePoint(x - 8, y - 8);
    includePoint(x + pos.width + 8, y + pos.height + 8);

    const shape = meta?.shape ?? "rounded";
    let shapeEl: string;
    if (shape === "circle") {
      const r = Math.min(pos.width, pos.height) / 2;
      shapeEl = `<circle cx="${pos.x.toFixed(1)}" cy="${pos.y.toFixed(1)}" r="${r.toFixed(1)}" fill="${nodeFill}" stroke="${nodeStroke}" stroke-width="1.5" />`;
    } else if (shape === "diamond") {
      const top = `${pos.x.toFixed(1)},${y.toFixed(1)}`;
      const right = `${(x + pos.width).toFixed(1)},${pos.y.toFixed(1)}`;
      const bottom = `${pos.x.toFixed(1)},${(y + pos.height).toFixed(1)}`;
      const left = `${x.toFixed(1)},${pos.y.toFixed(1)}`;
      shapeEl = `<polygon points="${top} ${right} ${bottom} ${left}" fill="${nodeFill}" stroke="${nodeStroke}" stroke-width="1.5" />`;
    } else {
      const rx = shape === "rect" ? "2" : "6";
      shapeEl = `<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${pos.width.toFixed(1)}" height="${pos.height.toFixed(1)}" rx="${rx}" fill="${nodeFill}" stroke="${nodeStroke}" stroke-width="1.5" />`;
    }

    const lines = (meta?.label ?? id).split("\n");
    const lineHeight = 17;
    const startY = pos.y - ((lines.length - 1) * lineHeight) / 2 + 4.5;
    const textEls = lines
      .map(
        (line, li) =>
          `<text x="${pos.x.toFixed(1)}" y="${(startY + li * lineHeight).toFixed(1)}" text-anchor="middle" fill="${textColor}" font-family="system-ui, -apple-system, sans-serif" font-size="13" font-weight="500">${escapeXml(line)}</text>`,
      )
      .join("");
    nodeSvgParts.push(`<g>${shapeEl}${textEls}</g>`);
  }

  const edgeSvgParts: string[] = [];
  for (const e of g.edges()) {
    const idx = Number((e.name ?? "e0").slice(1));
    const edgeSpec = spec.edges[idx];
    const layoutEdge = g.edge(e);
    for (const p of layoutEdge.points) {
      includePoint(p.x - 10, p.y - 10);
      includePoint(p.x + 10, p.y + 10);
    }
    const d = buildPolylinePath(layoutEdge.points);
    const markerEnd = edgeSpec?.directed ? ' marker-end="url(#bd-arrow-end)"' : "";
    const markerStart = edgeSpec?.bidirectional ? ' marker-start="url(#bd-arrow-start)"' : "";
    let labelEl = "";
    if (edgeSpec?.label && layoutEdge.x !== undefined && layoutEdge.y !== undefined) {
      const bw = Math.max(24, edgeSpec.label.length * 7.2 + 10);
      const bh = 18;
      includePoint(layoutEdge.x - bw / 2, layoutEdge.y - bh / 2);
      includePoint(layoutEdge.x + bw / 2, layoutEdge.y + bh / 2);
      labelEl =
        `<rect x="${(layoutEdge.x - bw / 2).toFixed(1)}" y="${(layoutEdge.y - bh / 2).toFixed(1)}" width="${bw.toFixed(1)}" height="${bh}" rx="3" fill="${labelBg}" />` +
        `<text x="${layoutEdge.x.toFixed(1)}" y="${(layoutEdge.y + 4).toFixed(1)}" text-anchor="middle" fill="${mutedText}" font-family="system-ui, -apple-system, sans-serif" font-size="11.5">${escapeXml(edgeSpec.label)}</text>`;
    }
    edgeSvgParts.push(
      `<g><path d="${d}" fill="none" stroke="${edgeStroke}" stroke-width="1.5"${markerEnd}${markerStart} />${labelEl}</g>`,
    );
  }

  const pad = 16;
  const vx = Math.floor((Number.isFinite(minX) ? minX : 0) - pad);
  const vy = Math.floor((Number.isFinite(minY) ? minY : 0) - pad);
  const vw = Math.max(120, Math.ceil((Number.isFinite(maxX) ? maxX : 120) - vx + pad));
  const vh = Math.max(60, Math.ceil((Number.isFinite(maxY) ? maxY : 60) - vy + pad));

  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${vx} ${vy} ${vw} ${vh}" width="${vw}" height="${vh}">` +
    `<defs>` +
    `<marker id="bd-arrow-end" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 1 L 10 5 L 0 9 z" fill="${edgeStroke}" /></marker>` +
    `<marker id="bd-arrow-start" viewBox="0 0 10 10" refX="1" refY="5" markerWidth="7" markerHeight="7" orient="auto"><path d="M 10 1 L 0 5 L 10 9 z" fill="${edgeStroke}" /></marker>` +
    `</defs>` +
    `${edgeSvgParts.join("")}${nodeSvgParts.join("")}` +
    `</svg>`
  );
}
