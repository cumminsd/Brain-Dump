import type {
  Completion,
  CompletionContext,
  CompletionResult,
  CompletionSource,
} from "@codemirror/autocomplete";

export type WikiTargetInput = string | { path: string; aliases?: string[] };

export interface WikiLinkSuggestion {
  title: string;
  subtitle?: string;
  insertTarget: string;
  isAlias: boolean;
  path: string;
}

interface WikiLinkCompletion extends Completion {
  wikiSubtitle?: string;
  wikiIsAlias?: boolean;
}

interface RankedSuggestion {
  rank: number;
  suggestion: WikiLinkSuggestion;
}

/** Splits a WikiLink target path into its optional folder prefix (with trailing slash) and file name. */
export function splitWikiPath(path: string): { folder?: string; fileName: string } {
  const lastSlash = path.lastIndexOf("/");
  if (lastSlash < 0) {
    return { fileName: path };
  }
  return {
    folder: path.slice(0, lastSlash + 1),
    fileName: path.slice(lastSlash + 1),
  };
}

function scoreMatch(titleLower: string, fullPathLower: string, queryLower: string): number {
  if (!queryLower) return 0;
  if (titleLower === queryLower) return 1;
  if (titleLower.startsWith(queryLower)) return 2;
  if (titleLower.includes(queryLower)) return 3;
  if (fullPathLower.includes(queryLower)) return 4;
  return -1;
}

/**
 * Builds ranked WikiLink autocomplete suggestions containing both matching file names
 * and matching frontmatter aliases in Obsidian's layout.
 */
export function buildWikiLinkSuggestions(
  targets: readonly WikiTargetInput[],
  query: string,
  limit = 16,
): WikiLinkSuggestion[] {
  const q = query.trim().toLowerCase();
  const ranked: RankedSuggestion[] = [];

  for (const raw of targets) {
    const path = typeof raw === "string" ? raw : raw.path;
    const aliases = typeof raw === "string" ? [] : (raw.aliases ?? []);
    const { folder, fileName } = splitWikiPath(path);
    const pathLower = path.toLowerCase();
    const fileLower = fileName.toLowerCase();

    const fileRank = scoreMatch(fileLower, pathLower, q);
    if (fileRank >= 0) {
      ranked.push({
        rank: fileRank,
        suggestion: {
          title: fileName,
          subtitle: folder,
          insertTarget: path,
          isAlias: false,
          path,
        },
      });
    }

    const seenAliases = new Set<string>();
    for (const rawAlias of aliases) {
      const alias = rawAlias.trim();
      if (!alias) continue;
      const aliasLower = alias.toLowerCase();
      if (seenAliases.has(aliasLower)) continue;
      seenAliases.add(aliasLower);

      const aliasRank = q === "" ? 0 : scoreMatch(aliasLower, aliasLower, q);
      if (aliasRank >= 0) {
        ranked.push({
          rank: aliasRank,
          suggestion: {
            title: alias,
            subtitle: path,
            insertTarget: `${path}|${alias}`,
            isAlias: true,
            path,
          },
        });
      }
    }
  }

  ranked.sort((a, b) => {
    if (a.rank !== b.rank) return a.rank - b.rank;
    const cmp = a.suggestion.title.localeCompare(b.suggestion.title);
    if (cmp !== 0) return cmp;
    if (a.suggestion.isAlias !== b.suggestion.isAlias) {
      return a.suggestion.isAlias ? -1 : 1;
    }
    return a.suggestion.path.localeCompare(b.suggestion.path);
  });

  return ranked.slice(0, limit).map((item) => item.suggestion);
}

function createAliasArrowIcon(): HTMLElement {
  const span = document.createElement("span");
  span.className = "cm-bd-wiki-alias-icon";
  span.setAttribute("aria-label", "Alias");
  span.title = "Alias";
  const svgNS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(svgNS, "svg");
  svg.setAttribute("width", "14");
  svg.setAttribute("height", "14");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "2");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  const poly = document.createElementNS(svgNS, "polyline");
  poly.setAttribute("points", "15 14 20 9 15 4");
  const path = document.createElementNS(svgNS, "path");
  path.setAttribute("d", "M4 20v-7a4 4 0 0 1 4-4h12");
  svg.appendChild(poly);
  svg.appendChild(path);
  span.appendChild(svg);
  return span;
}

/** CodeMirror `autocompletion({ addToOptions })` entries for Obsidian-style WikiLink rows. */
export const wikiLinkAddToOptions = [
  {
    render: (completion: Completion) => {
      const subtitle = (completion as WikiLinkCompletion).wikiSubtitle;
      if (!subtitle) return null;
      const div = document.createElement("div");
      div.className = "cm-bd-wiki-subtitle";
      div.textContent = subtitle;
      return div;
    },
    position: 60,
  },
  {
    render: (completion: Completion) => {
      if (!(completion as WikiLinkCompletion).wikiIsAlias) return null;
      return createAliasArrowIcon();
    },
    position: 90,
  },
];

/** CodeMirror CompletionSource for `[[WikiLinks]]` showing both aliases and file names. */
export function createWikiLinkCompletionSource(
  getTargets: () => readonly WikiTargetInput[],
): CompletionSource {
  return (context: CompletionContext): CompletionResult | null => {
    const match = context.matchBefore(/\[\[[^\]\n]*/);
    if (!match) return null;
    const targets = getTargets();
    if (targets.length === 0) return null;

    const query = match.text.slice(2);
    const qLower = query.trim().toLowerCase();
    const suggestions = buildWikiLinkSuggestions(targets, query);
    if (suggestions.length === 0) return null;

    const hasClosing =
      context.state.doc.sliceString(context.pos, context.pos + 2) === "]]";

    const options: WikiLinkCompletion[] = suggestions.map((s) => ({
      label: s.title,
      type: s.isAlias ? "wiki-alias" : "wiki-file",
      apply: hasClosing
        ? (view, _completion, from, to) => {
            const closing = view.state.doc.sliceString(to, to + 2) === "]]" ? 2 : 0;
            const insert = `${s.insertTarget}]]`;
            view.dispatch({
              changes: { from, to: to + closing, insert },
              selection: { anchor: from + insert.length },
              userEvent: "input.complete",
            });
          }
        : `${s.insertTarget}]]`,
      wikiSubtitle: s.subtitle,
      wikiIsAlias: s.isAlias,
    }));

    return {
      from: match.from + 2,
      options,
      filter: false,
      getMatch: (completion) => {
        if (!qLower) return [];
        const idx = completion.label.toLowerCase().indexOf(qLower);
        return idx >= 0 ? [idx, idx + qLower.length] : [];
      },
    };
  };
}
