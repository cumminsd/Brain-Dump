import {
  renderGraphSpecToSvg,
  type GraphEdgeSpec,
  type GraphNodeSpec,
  type GraphRankDir,
  type GraphSpec,
} from "./graphLayout";

function stripComments(src: string): string {
  return src
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/\/\/[^\n]*/g, "")
    .replace(/#[^\n]*/g, "");
}

function unquote(raw: string): string {
  const t = raw.trim();
  if (t.length >= 2 && ((t.startsWith('"') && t.endsWith('"')) || (t.startsWith("'") && t.endsWith("'")))) {
    return t.slice(1, -1).replace(/\\n/g, "\n").replace(/\\"/g, '"');
  }
  return t;
}

function parseAttrs(attrBlock: string): Record<string, string> {
  const attrs: Record<string, string> = {};
  const re = /([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*("(?:[^"\\]|\\.)*"|[^,\s\]]+)/g;
  for (const m of attrBlock.matchAll(re)) {
    attrs[m[1].toLowerCase()] = unquote(m[2]);
  }
  return attrs;
}

function mapDotShape(raw?: string): GraphNodeSpec["shape"] {
  const s = (raw ?? "").toLowerCase();
  if (s === "circle" || s === "ellipse" || s === "doublecircle") return "circle";
  if (s === "diamond" || s === "mdiamond") return "diamond";
  if (s === "box" || s === "rect" || s === "rectangle" || s === "square") return "rect";
  return "rounded";
}

/** Parses a Graphviz DOT graph/digraph into a structured GraphSpec. */
export function parseDotGraph(source: string): GraphSpec {
  const trimmed = source.trim();
  if (!trimmed) {
    throw new Error("Empty Graphviz DOT block.");
  }

  const clean = stripComments(trimmed);
  const headerMatch = /^\s*(?:strict\s+)?(digraph|graph)\b[^{]*\{([\s\S]*)\}\s*$/i.exec(clean);
  if (!headerMatch) {
    throw new Error("Invalid DOT syntax: expected `digraph { ... }` or `graph { ... }`.");
  }

  const isDigraph = headerMatch[1].toLowerCase() === "digraph";
  const body = headerMatch[2];
  let rankdir: GraphRankDir = "TB";
  const nodes = new Map<string, GraphNodeSpec>();
  const edges: GraphEdgeSpec[] = [];

  const ensureNode = (rawId: string, attrs?: Record<string, string>) => {
    const id = unquote(rawId);
    if (!id) return "";
    const existing = nodes.get(id);
    if (!existing) {
      nodes.set(id, {
        id,
        label: attrs?.label ?? id,
        shape: mapDotShape(attrs?.shape),
      });
    } else if (attrs) {
      if (attrs.label !== undefined) existing.label = attrs.label;
      if (attrs.shape !== undefined) existing.shape = mapDotShape(attrs.shape);
    }
    return id;
  };

  // Split statements on ; or newlines outside brackets/quotes
  const stmts: string[] = [];
  let current = "";
  let bracketDepth = 0;
  let inQuotes = false;
  for (let i = 0; i < body.length; i += 1) {
    const ch = body[i];
    if (ch === '"' && body[i - 1] !== "\\") {
      inQuotes = !inQuotes;
      current += ch;
      continue;
    }
    if (!inQuotes) {
      if (ch === "[") bracketDepth += 1;
      else if (ch === "]" && bracketDepth > 0) bracketDepth -= 1;
      else if ((ch === ";" || ch === "\n") && bracketDepth === 0) {
        const s = current.trim();
        if (s) stmts.push(s);
        current = "";
        continue;
      }
    }
    current += ch;
  }
  if (current.trim()) stmts.push(current.trim());

  for (const stmt of stmts) {
    if (stmt === "{" || stmt === "}" || /^subgraph\b/i.test(stmt)) continue;

    const rankMatch = /^rankdir\s*=\s*["']?(TB|LR|BT|RL)["']?$/i.exec(stmt);
    if (rankMatch) {
      rankdir = rankMatch[1].toUpperCase() as GraphRankDir;
      continue;
    }

    if (/^(graph|node|edge)\s*\[/i.test(stmt) || /^[a-zA-Z_][a-zA-Z0-9_]*\s*=/.test(stmt)) {
      continue;
    }

    // Separate trailing [...] attribute block if present
    let mainPart = stmt;
    let attrs: Record<string, string> = {};
    const attrMatch = /\[([\s\S]*)\]\s*$/.exec(stmt);
    if (attrMatch) {
      attrs = parseAttrs(attrMatch[1]);
      mainPart = stmt.slice(0, attrMatch.index).trim();
    }

    const edgeOp = mainPart.includes("->") ? "->" : mainPart.includes("--") ? "--" : null;
    if (edgeOp) {
      const parts = mainPart
        .split(edgeOp)
        .map((p) => p.trim().replace(/^\{|\}$/g, "").trim())
        .filter(Boolean);
      const directed = isDigraph && edgeOp === "->";
      for (let i = 0; i < parts.length - 1; i += 1) {
        const fromId = ensureNode(parts[i]);
        const toId = ensureNode(parts[i + 1]);
        if (fromId && toId) {
          edges.push({
            from: fromId,
            to: toId,
            label: attrs.label,
            directed,
          });
        }
      }
    } else if (mainPart) {
      ensureNode(mainPart, attrs);
    }
  }

  return {
    rankdir,
    nodes: [...nodes.values()],
    edges,
  };
}

export function renderDotSvg(source: string, isDark: boolean): string {
  const spec = parseDotGraph(source);
  return renderGraphSpecToSvg(spec, isDark);
}
