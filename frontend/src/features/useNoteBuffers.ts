import { useCallback, useEffect, useRef, useState } from "react";
import { formatAllMarkdownTables } from "../editor/markdownTable";

const WAL_DEBOUNCE_MS = 150;

export interface UseNoteBuffersOptions {
  readNote?: (relPath: string) => Promise<{ content: string }>;
  saveNote?: (relPath: string, content: string) => Promise<void>;
  setDirtyBuffer?: (relPath: string, content: string, dirty: boolean) => Promise<void>;
  onError: (msg: string | null) => void;
  onEventSaved?: (relPath: string) => void;
  onAfterSave?: (relPath: string) => Promise<void> | void;
  isVirtualPath?: (relPath: string) => boolean;
  formatTitle?: (relPath: string) => string;
}

export function useNoteBuffers({
  readNote,
  saveNote,
  setDirtyBuffer,
  onError,
  onEventSaved,
  onAfterSave,
  isVirtualPath,
  formatTitle,
}: UseNoteBuffersOptions) {
  const [noteBuffers, setNoteBuffers] = useState<Record<string, string>>({});
  const [loadedNotes, setLoadedNotes] = useState<Record<string, boolean>>({});
  const [saveState, setSaveState] = useState<"saved" | "saving" | "unsaved">("saved");

  const noteBuffersRef = useRef(noteBuffers);
  noteBuffersRef.current = noteBuffers;
  const loadedNotesRef = useRef<Record<string, boolean>>({});
  loadedNotesRef.current = loadedNotes;
  const failedNotesRef = useRef<Set<string>>(new Set());
  const loadingNotesRef = useRef<Set<string>>(new Set());
  const movedAwayPathsRef = useRef<Set<string>>(new Set());
  const pendingSavesRef = useRef<Record<string, string>>({});
  const inFlightSavesRef = useRef<Record<string, string>>({});
  const saveTimersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  const walTimersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({});

  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;
  const onEventSavedRef = useRef(onEventSaved);
  onEventSavedRef.current = onEventSaved;
  const onAfterSaveRef = useRef(onAfterSave);
  onAfterSaveRef.current = onAfterSave;

  useEffect(() => {
    const flushPendingSaves = () => {
      for (const timer of Object.values(walTimersRef.current)) {
        clearTimeout(timer);
      }
      walTimersRef.current = {};
      const timers = saveTimersRef.current;
      for (const timer of Object.values(timers)) {
        clearTimeout(timer);
      }
      saveTimersRef.current = {};
      if (!saveNote) {
        return;
      }
      const pending = pendingSavesRef.current;
      const entries = Object.entries(pending);
      pendingSavesRef.current = {};
      for (const [relPath, content] of entries) {
        void saveNote(relPath, formatAllMarkdownTables(content)).catch((err: unknown) => {
          onErrorRef.current(err instanceof Error ? err.message : `Failed to save ${relPath}`);
        });
      }
    };
    window.addEventListener("beforeunload", flushPendingSaves);
    return () => {
      window.removeEventListener("beforeunload", flushPendingSaves);
      flushPendingSaves();
    };
  }, [saveNote]);

  const isVirtualPathRef = useRef(isVirtualPath);
  isVirtualPathRef.current = isVirtualPath;
  const formatTitleRef = useRef(formatTitle);
  formatTitleRef.current = formatTitle;

  const ensureNoteLoaded = useCallback(
    (relPath: string) => {
      if (
        !readNote ||
        loadedNotesRef.current[relPath] ||
        failedNotesRef.current.has(relPath) ||
        loadingNotesRef.current.has(relPath) ||
        movedAwayPathsRef.current.has(relPath)
      ) {
        return;
      }
      loadingNotesRef.current.add(relPath);
      readNote(relPath)
        .then((doc) => {
          failedNotesRef.current.delete(relPath);
          loadedNotesRef.current[relPath] = true;
          setLoadedNotes((prev) => ({ ...prev, [relPath]: true }));
          if (
            pendingSavesRef.current[relPath] === undefined &&
            inFlightSavesRef.current[relPath] === undefined &&
            saveTimersRef.current[relPath] === undefined
          ) {
            setNoteBuffers((prev) => ({ ...prev, [relPath]: doc.content }));
          }
        })
        .catch((err: unknown) => {
          if (isVirtualPathRef.current?.(relPath)) {
            const stem = relPath.split("/").pop()?.replace(/\.md$/i, "") ?? relPath;
            const title = formatTitleRef.current?.(relPath) ?? stem;
            failedNotesRef.current.delete(relPath);
            loadedNotesRef.current[relPath] = true;
            setLoadedNotes((prev) => ({ ...prev, [relPath]: true }));
            setNoteBuffers((prev) => ({ ...prev, [relPath]: `# ${title}\n` }));
            return;
          }
          failedNotesRef.current.add(relPath);
          loadedNotesRef.current[relPath] = false;
          setLoadedNotes((prev) => ({ ...prev, [relPath]: false }));
          const msg = err instanceof Error ? err.message : String(err);
          onErrorRef.current(msg ? `Failed to open ${relPath}: ${msg}` : `Failed to open ${relPath}`);
        })
        .finally(() => {
          loadingNotesRef.current.delete(relPath);
        });
    },
    [readNote],
  );

  const handleNoteChange = useCallback(
    (relPath: string, next: string) => {
      setNoteBuffers((prev) => ({ ...prev, [relPath]: next }));
      if (!saveNote) {
        return;
      }
      pendingSavesRef.current[relPath] = next;
      setSaveState("unsaved");
      if (saveTimersRef.current[relPath]) {
        clearTimeout(saveTimersRef.current[relPath]);
      }
      if (setDirtyBuffer) {
        if (walTimersRef.current[relPath]) {
          clearTimeout(walTimersRef.current[relPath]);
        }
        walTimersRef.current[relPath] = setTimeout(() => {
          delete walTimersRef.current[relPath];
          void setDirtyBuffer(relPath, next, true).catch((err: unknown) => {
            console.error(`WAL dirty buffer sync failed for ${relPath}:`, err);
          });
        }, WAL_DEBOUNCE_MS);
      }
      saveTimersRef.current[relPath] = setTimeout(() => {
        if (walTimersRef.current[relPath]) {
          clearTimeout(walTimersRef.current[relPath]);
          delete walTimersRef.current[relPath];
        }
        delete saveTimersRef.current[relPath];
        delete pendingSavesRef.current[relPath];
        const formatted = formatAllMarkdownTables(next);
        inFlightSavesRef.current[relPath] = formatted;
        setSaveState("saving");
        saveNote(relPath, formatted)
          .then(async () => {
            if (inFlightSavesRef.current[relPath] === formatted) {
              delete inFlightSavesRef.current[relPath];
            }
            if (Object.keys(inFlightSavesRef.current).length > 0) {
              setSaveState("saving");
            } else if (
              Object.keys(pendingSavesRef.current).length > 0 ||
              Object.keys(saveTimersRef.current).length > 0
            ) {
              setSaveState("unsaved");
            } else {
              setSaveState("saved");
            }
            if (relPath.startsWith("events/")) {
              onEventSavedRef.current?.(relPath);
              if (readNote) {
                const openNotes = Object.keys(loadedNotesRef.current).filter(
                  (p) =>
                    !p.startsWith("events/") &&
                    pendingSavesRef.current[p] === undefined &&
                    inFlightSavesRef.current[p] === undefined &&
                    saveTimersRef.current[p] === undefined,
                );
                await Promise.all(
                  openNotes.map(async (notePath) => {
                    try {
                      const updatedDoc = await readNote(notePath);
                      if (
                        pendingSavesRef.current[notePath] === undefined &&
                        inFlightSavesRef.current[notePath] === undefined &&
                        saveTimersRef.current[notePath] === undefined
                      ) {
                        setNoteBuffers((prev) => ({ ...prev, [notePath]: updatedDoc.content }));
                      }
                    } catch (err: unknown) {
                      console.error(`Failed to reload note ${notePath} after event save:`, err);
                    }
                  }),
                );
              }
            }
            await onAfterSaveRef.current?.(relPath);
          })
          .catch(async (err: unknown) => {
            const msg = err instanceof Error ? err.message : `Failed to save ${relPath}`;
            onErrorRef.current(msg);
            if (/already exists/i.test(msg) && readNote) {
              try {
                const doc = await readNote(relPath);
                if (doc?.content !== undefined) {
                  setNoteBuffers((prev) => ({ ...prev, [relPath]: doc.content }));
                  setSaveState("saved");
                  return;
                }
              } catch (reloadErr: unknown) {
                console.error(`Failed to reload ${relPath} after save conflict:`, reloadErr);
              }
            }
            setSaveState("unsaved");
          })
          .finally(() => {
            if (inFlightSavesRef.current[relPath] === formatted) {
              delete inFlightSavesRef.current[relPath];
            }
          });
      }, 500);
    },
    [readNote, saveNote, setDirtyBuffer],
  );

  const resetNoteBuffers = useCallback(() => {
    for (const timer of Object.values(walTimersRef.current)) {
      clearTimeout(timer);
    }
    walTimersRef.current = {};
    for (const timer of Object.values(saveTimersRef.current)) {
      clearTimeout(timer);
    }
    saveTimersRef.current = {};
    pendingSavesRef.current = {};
    inFlightSavesRef.current = {};
    failedNotesRef.current.clear();
    loadingNotesRef.current.clear();
    movedAwayPathsRef.current.clear();
    setNoteBuffers({});
    setLoadedNotes({});
    setSaveState("saved");
  }, []);

  return {
    noteBuffers,
    setNoteBuffers,
    noteBuffersRef,
    loadedNotes,
    setLoadedNotes,
    loadedNotesRef,
    saveState,
    setSaveState,
    failedNotesRef,
    loadingNotesRef,
    movedAwayPathsRef,
    pendingSavesRef,
    inFlightSavesRef,
    saveTimersRef,
    ensureNoteLoaded,
    handleNoteChange,
    resetNoteBuffers,
  };
}
