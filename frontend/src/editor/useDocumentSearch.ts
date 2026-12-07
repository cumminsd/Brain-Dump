import { StateEffect, StateField } from "@codemirror/state";
import { Decoration, type DecorationSet, EditorView } from "@codemirror/view";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { findMatchOffsets } from "../features/highlightText";
import type { LinkedEventEntry, SearchHighlightState } from "../features/types";
import {
  findProtectedEventsFooterSpan,
  getFrontmatterBodyStart,
  protectedEventsFooterSpanField,
  sortLinkedEventsNewestFirst,
} from "./eventsFooterParser";

export const setDocSearchHighlightsEffect = StateEffect.define<DecorationSet>();

export const docSearchHighlightField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    for (const effect of tr.effects) {
      if (effect.is(setDocSearchHighlightsEffect)) {
        return effect.value;
      }
    }
    return tr.docChanged ? deco.map(tr.changes) : deco;
  },
  provide: (f) => EditorView.decorations.from(f),
});

export interface UseDocumentSearchOptions {
  viewRef: React.RefObject<EditorView | null>;
  docVersion?: number;
  isSourceMode: boolean;
  isEvent: boolean;
  footerEvents: LinkedEventEntry[];
  onBeforeSearchScroll?: () => void;
}

export function useDocumentSearch({
  viewRef,
  docVersion: externalDocVersion,
  isSourceMode,
  isEvent,
  footerEvents,
  onBeforeSearchScroll,
}: UseDocumentSearchOptions) {
  const [internalDocVersion, setInternalDocVersion] = useState(0);
  const docVersion = externalDocVersion ?? internalDocVersion;
  const [findOpen, setFindOpen] = useState(false);
  const [replaceOpen, setReplaceOpen] = useState(false);
  const [findQuery, setFindQueryState] = useState("");
  const [replaceQuery, setReplaceQuery] = useState("");
  const [caseSensitive, setCaseSensitiveState] = useState(false);
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);
  const findInputRef = useRef<HTMLInputElement>(null);
  const lastCmDecoKeyRef = useRef<string>("");
  const onBeforeSearchScrollRef = useRef(onBeforeSearchScroll);
  onBeforeSearchScrollRef.current = onBeforeSearchScroll;

  const { noteMatches, eventMatches } = useMemo(() => {
    void docVersion;
    if (!findOpen || !findQuery) {
      return {
        noteMatches: [] as Array<{ from: number; to: number }>,
        eventMatches: [] as Array<{ eventId: string; matchInCard: number }>,
      };
    }

    const view = viewRef.current;
    let nMatches: Array<{ from: number; to: number }> = [];
    if (view) {
      const doc = view.state.doc;
      const fieldSpan = view.state.field(protectedEventsFooterSpanField, false);
      const footerSpan =
        !isSourceMode && !isEvent
          ? fieldSpan !== undefined
            ? fieldSpan
            : findProtectedEventsFooterSpan(doc)
          : null;
      const rawText = footerSpan ? doc.sliceString(0, footerSpan.from) : doc.toString();
      const bodyStart = !isSourceMode && !isEvent ? getFrontmatterBodyStart(rawText) : 0;
      nMatches = findMatchOffsets(rawText.slice(bodyStart), findQuery, caseSensitive).map((m) => ({
        from: m.from + bodyStart,
        to: m.to + bodyStart,
      }));
    }

    const sortedEvents = !isSourceMode && !isEvent ? sortLinkedEventsNewestFirst(footerEvents) : [];
    const eMatches: Array<{ eventId: string; matchInCard: number }> = [];
    for (const ev of sortedEvents) {
      const titleCount = findMatchOffsets(ev.title, findQuery, caseSensitive).length;
      const bodyCount = ev.body ? findMatchOffsets(ev.body, findQuery, caseSensitive).length : 0;
      const cardTotal = titleCount + bodyCount;
      for (let i = 0; i < cardTotal; i++) {
        eMatches.push({ eventId: ev.id, matchInCard: i });
      }
    }

    return { noteMatches: nMatches, eventMatches: eMatches };
  }, [caseSensitive, docVersion, findOpen, findQuery, footerEvents, isEvent, isSourceMode, viewRef]);

  const totalMatches = noteMatches.length + eventMatches.length;
  const clampedMatchIdx =
    totalMatches > 0 ? ((activeMatchIdx % totalMatches) + totalMatches) % totalMatches : 0;
  const activeIsNote = clampedMatchIdx < noteMatches.length;

  useEffect(() => {
    const view = viewRef.current;
    if (!findOpen || !findQuery) {
      lastCmDecoKeyRef.current = "";
      if (view) {
        view.dispatch({ effects: setDocSearchHighlightsEffect.of(Decoration.none) });
      }
      return;
    }

    if (totalMatches > 0) {
      onBeforeSearchScrollRef.current?.();
    }

    if (!view) return;
    const cmDecoKey = `${findQuery}\0${caseSensitive ? "1" : "0"}\0${docVersion}\0${activeIsNote ? clampedMatchIdx : "none"}`;
    const effects: StateEffect<unknown>[] = [];
    if (lastCmDecoKeyRef.current !== cmDecoKey) {
      lastCmDecoKeyRef.current = cmDecoKey;
      const decorations = noteMatches.map((m, idx) =>
        Decoration.mark({
          class:
            activeIsNote && idx === clampedMatchIdx
              ? "cm-bd-search-match cm-bd-search-match-active"
              : "cm-bd-search-match",
        }).range(m.from, m.to),
      );
      effects.push(setDocSearchHighlightsEffect.of(Decoration.set(decorations, true)));
    }
    if (activeIsNote && noteMatches[clampedMatchIdx]) {
      effects.push(EditorView.scrollIntoView(noteMatches[clampedMatchIdx].from, { y: "center" }));
    }
    if (effects.length > 0) {
      view.dispatch({ effects });
    }
  }, [activeIsNote, caseSensitive, clampedMatchIdx, docVersion, findOpen, findQuery, noteMatches, totalMatches, viewRef]);

  const searchHighlight: SearchHighlightState | undefined = useMemo(() => {
    if (!findOpen || !findQuery) return undefined;
    if (!activeIsNote && totalMatches > 0) {
      const evMatch = eventMatches[clampedMatchIdx - noteMatches.length];
      return {
        query: findQuery,
        caseSensitive,
        activeEventId: evMatch?.eventId,
        activeMatchInCard: evMatch?.matchInCard,
      };
    }
    return {
      query: findQuery,
      caseSensitive,
    };
  }, [activeIsNote, caseSensitive, clampedMatchIdx, eventMatches, findOpen, findQuery, noteMatches.length, totalMatches]);

  const setFindQuery = useCallback((next: string) => {
    setFindQueryState(next);
    setActiveMatchIdx(0);
  }, []);

  const toggleCaseSensitive = useCallback(() => {
    setCaseSensitiveState((prev) => !prev);
    setActiveMatchIdx(0);
  }, []);

  const toggleReplace = useCallback(() => {
    setReplaceOpen((prev) => !prev);
  }, []);

  const stepMatch = useCallback(
    (delta: number) => {
      if (totalMatches === 0) return;
      setActiveMatchIdx((prev) => (((prev + delta) % totalMatches) + totalMatches) % totalMatches);
    },
    [totalMatches],
  );

  const bumpDocVersion = useCallback(() => {
    setInternalDocVersion((v) => v + 1);
  }, []);

  const openFindBar = useCallback(
    (withReplace: boolean) => {
      const view = viewRef.current;
      if (view) {
        const sel = view.state.selection.main;
        if (!sel.empty && sel.to - sel.from < 200) {
          const selectedText = view.state.doc.sliceString(sel.from, sel.to);
          if (!selectedText.includes("\n")) {
            setFindQueryState(selectedText);
            setActiveMatchIdx(0);
          }
        }
      }
      setInternalDocVersion((v) => v + 1);
      setFindOpen(true);
      if (withReplace) {
        setReplaceOpen(true);
      }
      window.requestAnimationFrame(() => {
        findInputRef.current?.focus();
        findInputRef.current?.select();
      });
    },
    [viewRef],
  );

  const closeFindBar = useCallback(() => {
    lastCmDecoKeyRef.current = "";
    if (viewRef.current) {
      viewRef.current.dispatch({ effects: setDocSearchHighlightsEffect.of(Decoration.none) });
    }
    setFindOpen(false);
    setReplaceOpen(false);
    viewRef.current?.focus();
  }, [viewRef]);

  const handleReplaceCurrent = useCallback(() => {
    const view = viewRef.current;
    if (!view || view.state.readOnly || noteMatches.length === 0) return;
    if (clampedMatchIdx >= noteMatches.length) return;
    const match = noteMatches[clampedMatchIdx];
    view.dispatch({
      changes: { from: match.from, to: match.to, insert: replaceQuery },
    });
  }, [clampedMatchIdx, noteMatches, replaceQuery, viewRef]);

  const handleReplaceAll = useCallback(() => {
    const view = viewRef.current;
    if (!view || view.state.readOnly || noteMatches.length === 0) return;
    view.dispatch({
      changes: noteMatches.map((m) => ({ from: m.from, to: m.to, insert: replaceQuery })),
    });
    setActiveMatchIdx(0);
  }, [noteMatches, replaceQuery, viewRef]);

  return {
    findInputRef,
    findOpen,
    replaceOpen,
    findQuery,
    replaceQuery,
    caseSensitive,
    noteMatches,
    totalMatches,
    clampedMatchIdx,
    searchHighlight,
    openFindBar,
    closeFindBar,
    bumpDocVersion,
    setFindQuery,
    setReplaceQuery,
    toggleReplace,
    toggleCaseSensitive,
    stepMatch,
    handleReplaceCurrent,
    handleReplaceAll,
  };
}
