import { normalizeLanguage } from "./registry";

export interface SpecialBlockHelpEntry {
  id: string;
  aliases: string[];
  title: string;
  summary: string;
  example: string;
  docsUrl?: string;
}

export const SPECIAL_CODE_BLOCK_HELP: SpecialBlockHelpEntry[] = [
  {
    id: "math",
    aliases: ["math"],
    title: "Math Calculator (mathjs)",
    summary: "Evaluate sequential math, variables, percentages, currency, and unit conversions; end lines with => to display outputs and use # for section headers.",
    example: [
      "# Monthly Budget",
      "income = $5,000",
      "net = income - (income * 22%) =>",
      "# Units & Conversions",
      "dist = (100 miles / hour) * 2 hours =>",
      "100 miles to km =>",
    ].join("\n"),
    docsUrl: "https://mathjs.org/docs/datatypes/units.html",
  },
  {
    id: "csv",
    aliases: ["csv", "tsv"],
    title: "CSV / TSV Table",
    summary: "Renders comma- or tab-separated data as a formatted table.",
    example: [
      "Name,Role,Allocation",
      'Alice,Backend,"80%"',
      "Bob,Frontend,100%",
    ].join("\n"),
  },
  {
    id: "latex",
    aliases: ["latex", "tex"],
    title: "LaTeX Equations",
    summary: "Typesets mathematical formulas using KaTeX.",
    example: String.raw`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`,
    docsUrl: "https://katex.org/docs/supported",
  },
  {
    id: "vega-lite",
    aliases: ["vega-lite", "vega", "chart"],
    title: "Vega-Lite / Vega Charts",
    summary: "Renders interactive SVG charts from JSON specifications.",
    example: JSON.stringify(
      {
        mark: { type: "bar", color: "#61afef" },
        data: {
          values: [
            { month: "Jan", amount: 1200 },
            { month: "Feb", amount: 1850 },
          ],
        },
        encoding: {
          x: { field: "month", type: "nominal" },
          y: { field: "amount", type: "quantitative" },
        },
      },
      null,
      2,
    ),
    docsUrl: "https://vega.github.io/vega-lite/docs/",
  },
  {
    id: "query",
    aliases: ["query"],
    title: "Live Notes & Events Query",
    summary: "Queries notes (and notes linked from matching events with from: all) using key: value filters.",
    example: [
      "title: Matching Notes",
      "from: all",
      "search: budget",
      "limit: 15",
    ].join("\n"),
  },
  {
    id: "tasks",
    aliases: ["tasks"],
    title: "Live Tasks Query",
    summary: "Lists interactive todos filtered by status, category, priority, folder, or search text.",
    example: [
      "title: Open Security Tasks",
      "status: open",
      "category: Security",
      "limit: 10",
    ].join("\n"),
  },
  {
    id: "mermaid",
    aliases: ["mermaid"],
    title: "Mermaid Diagrams",
    summary: "Renders flowcharts, sequence diagrams, Gantt charts, and ER diagrams.",
    example: [
      "flowchart LR",
      "  Draft --> Review --> Published",
    ].join("\n"),
    docsUrl: "https://mermaid.js.org/intro/",
  },
  {
    id: "dot",
    aliases: ["dot", "graphviz"],
    title: "Graphviz (DOT) Diagrams",
    summary: "Renders directed/undirected graphs, dependency trees, and state machines.",
    example: [
      "digraph G {",
      "  rankdir=LR;",
      "  API -> Worker -> SQLite;",
      "}",
    ].join("\n"),
    docsUrl: "https://graphviz.org/doc/info/lang.html",
  },
  {
    id: "d2",
    aliases: ["d2"],
    title: "D2 Architecture Diagrams",
    summary: "Modern text-to-diagram language for system architecture and flows.",
    example: [
      "client -> api: HTTPS",
      "api -> db: SQLite",
    ].join("\n"),
    docsUrl: "https://d2lang.com/tour/intro/",
  },
  {
    id: "callout",
    aliases: ["callout", "admonition"],
    title: "Callout / Admonition Card",
    summary: "Styled Note, Info, Tip, Warning, Caution, Important, or Decision card with Markdown support.",
    example: [
      "type: warning",
      "title: Check Before Deploying",
      "Run `task test` and verify **migrations**.",
    ].join("\n"),
  },
  {
    id: "timeline",
    aliases: ["timeline"],
    title: "Vertical & Horizontal Timeline",
    summary: "Renders dated milestones vertically (default) or horizontally (orientation: horizontal), with indented sub-milestones.",
    example: [
      "title: Q4 Milestones",
      "orientation: horizontal",
      "- 2026-11-01 | Kickoff | Aligned on goals",
      "  - 2026-11-05 | Subtask | Schema design",
      "- 2026-12-01 | Launch | Shipped v1.0",
    ].join("\n"),
  },
  {
    id: "json",
    aliases: ["json", "jsonc"],
    title: "JSON / JSONC Viewer",
    summary: "Formats and validates JSON or JSON with comments.",
    example: '{\n  "name": "Brain Dump",\n  "sync": true\n}',
  },
  {
    id: "markdown",
    aliases: ["markdown", "md"],
    title: "Embedded Markdown",
    summary: "Renders an inline formatted Markdown card inside your note.",
    example: "### Summary\n- **Status:** On track\n- Next step: review notes",
  },
];

export const SUPPORTED_CODE_LANGUAGES: string[] = [
  "bash",
  "c",
  "cpp",
  "csharp",
  "css",
  "diff",
  "dockerfile",
  "go",
  "graphql",
  "hcl",
  "html",
  "java",
  "javascript",
  "json",
  "kotlin",
  "markdown",
  "powershell",
  "proto",
  "python",
  "ruby",
  "rust",
  "sql",
  "toml",
  "typescript",
  "xml",
  "yaml",
];

export type CodeBlockHelpContent =
  | {
      kind: "special";
      entry: SpecialBlockHelpEntry;
      allSpecialBlocks: SpecialBlockHelpEntry[];
    }
  | {
      kind: "code";
      title: string;
      summary: string;
      languages: string[];
      specialBlockNames: string[];
    };

export function getCodeBlockHelp(rawLanguage: string): CodeBlockHelpContent {
  const norm = normalizeLanguage(rawLanguage);
  const special = SPECIAL_CODE_BLOCK_HELP.find((entry) => entry.aliases.includes(norm));
  if (special) {
    return {
      kind: "special",
      entry: special,
      allSpecialBlocks: SPECIAL_CODE_BLOCK_HELP,
    };
  }
  return {
    kind: "code",
    title: "Syntax-Highlighted Code Block",
    summary: "Supported languages (aliases like js, ts, py, sh, yml also work):",
    languages: SUPPORTED_CODE_LANGUAGES,
    specialBlockNames: SPECIAL_CODE_BLOCK_HELP.flatMap((s) => s.aliases),
  };
}
