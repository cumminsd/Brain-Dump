import {
  renderGraphSpecToSvg,
  type GraphEdgeSpec,
  type GraphNodeSpec,
  type GraphRankDir,
  type GraphSpec,
} from "./graphLayout";

function mapD2Direction(raw: string): GraphRankDir {
  switch (raw.trim().toLowerCase()) {
    case "right":
      return "LR";
    case "left":
      return "RL";
    case "up":
      return "BT";
    default:
      return "TB";
  }
}

function mapD2Shape(raw: string): GraphNodeSpec["shape"] {
  const s = raw.trim().toLowerCase();
  if (s === "circle" || s === "oval") return "circle";
  if (s === "diamond") return "diamond";
  if (s === "square" || s === "rectangle" || s === "page" || s === "cylinder") return "rect";
  return "rounded";
}

function unquote(raw: string): string {
  const t = raw.trim();
  if (t.length >= 2 && ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'")))) {
    return t.slice(1, -1);
  }
  return t;
}

/** Parses a D2 diagram source into a GraphSpec (supports direction, labels, shapes, edges, and comments). */
export function parseD2Graph(source: string): GraphSpec {
  const trimmed = source.trim();
  if (!trimmed) {
    throw new Error("Empty D2 diagram block.");
  }

  let rankdir: GraphRankDir = "TB";
  const nodes = new Map<string, GraphNodeSpec>();
  const edges: GraphEdgeSpec[] = [];

  const ensureNode = (rawId: string, label?: string): string => {
    const id = unquote(rawId);
    if (!id) return "";
    const existing = nodes.get(id);
    if (!existing) {
      nodes.set(id, { id, label: label ?? id, shape: "rounded" });
    } else if (label !== undefined) {
      existing.label = label;
    }
    return id;
  };

  for (const rawLine of trimmed.split(/\r?\n/)) {
    const line = rawLine.replace(/#.*$/, "").trim();
    if (!line || line === "{" || line === "}") continue;

    const dirMatch = /^direction:\s*(right|down|left|up)$/i.exec(line);
    if (dirMatch) {
      rankdir = mapD2Direction(dirMatch[1]);
      continue;
    }

    // Check edge statement: e.g. a -> b: label, a <-> b, a -- b, a <- b
    const edgeOpMatch = /(<->|->|<-|--)/.exec(line);
    if (edgeOpMatch) {
      let edgeExpr = line;
      let edgeLabel: string | undefined;
      const colonIdx = line.indexOf(":");
      if (colonIdx > edgeOpMatch.index) {
        edgeLabel = unquote(line.slice(colonIdx + 1));
        edgeExpr = line.slice(0, colonIdx).trim();
      }
      const opRe = /(<->|->|<-|--)/g;
      const tokens = edgeExpr.split(opRe).map((t) => t.trim()).filter(Boolean);
      for (let i = 0; i + 2 < tokens.length; i += 2) {
        const leftId = ensureNode(tokens[i]);
        const op = tokens[i + 1];
        const rightId = ensureNode(tokens[i + 2]);
        if (!leftId || !rightId) continue;
        if (op === "<-") {
          edges.push({ from: rightId, to: leftId, label: edgeLabel, directed: true, bidirectional: false });
        } else if (op === "<->") {
          edges.push({ from: leftId, to: rightId, label: edgeLabel, directed: true, bidirectional: true });
        } else if (op === "--") {
          edges.push({ from: leftId, to: rightId, label: edgeLabel, directed: false, bidirectional: false });
        } else {
          edges.push({ from: leftId, to: rightId, label: edgeLabel, directed: true, bidirectional: false });
        }
      }
      continue;
    }

    // Shape property: e.g. db.shape: cylinder
    const shapeMatch = /^([^.:]+)\.shape:\s*(.+)$/i.exec(line);
    if (shapeMatch) {
      const id = ensureNode(shapeMatch[1]);
      const node = nodes.get(id);
      if (node) node.shape = mapD2Shape(shapeMatch[2]);
      continue;
    }

    // Node declaration or container: `api: API Server` or `group: {`
    const colonIdx = line.indexOf(":");
    if (colonIdx > 0) {
      const rawId = line.slice(0, colonIdx).trim();
      const rawVal = line.slice(colonIdx + 1).trim();
      if (rawVal === "{") {
        ensureNode(rawId);
      } else {
        ensureNode(rawId, unquote(rawVal));
      }
      continue;
    }

    ensureNode(line.replace(/\{$/, "").trim());
  }

  return {
    rankdir,
    nodes: [...nodes.values()],
    edges,
  };
}

export function renderD2Svg(source: string, isDark: boolean): string {
  const spec = parseD2Graph(source);
  return renderGraphSpecToSvg(spec, isDark);
}
