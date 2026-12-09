declare module "dagre-d3-es/src/graphlib/index.js" {
  export class Graph {
    constructor(opts?: { multigraph?: boolean; compound?: boolean; directed?: boolean });
    setGraph(label: Record<string, unknown>): void;
    setDefaultEdgeLabel(fn: () => Record<string, unknown>): void;
    setNode(id: string, value: Record<string, unknown>): void;
    setEdge(v: string, w: string, value?: Record<string, unknown>, name?: string): void;
    nodes(): string[];
    node(id: string): { x: number; y: number; width: number; height: number; [k: string]: unknown };
    edges(): Array<{ v: string; w: string; name?: string }>;
    edge(e: { v: string; w: string; name?: string }): {
      points: Array<{ x: number; y: number }>;
      x?: number;
      y?: number;
      [k: string]: unknown;
    };
  }
}

declare module "dagre-d3-es/src/dagre/index.js" {
  import type { Graph } from "dagre-d3-es/src/graphlib/index.js";
  export function layout(g: Graph): void;
}
