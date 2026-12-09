import { useEffect, useMemo, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";
import type { QuickCaptureModalProps } from "./types";

export function QuickCaptureModal({
  isOpen,
  onClose,
  onSubmit,
  availableNotes = [],
}: QuickCaptureModalProps) {
  const [text, setText] = useState("");
  const [linkQuery, setLinkQuery] = useState("");
  const [activeOptionIdx, setActiveOptionIdx] = useState(0);
  const [linkedNotes, setLinkedNotes] = useState<string[]>([]);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  useEffect(() => {
    if (isOpen) {
      setText("");
      setLinkQuery("");
      setActiveOptionIdx(0);
      setLinkedNotes([]);
      setSubmitError(null);
    }
  }, [isOpen]);

  const matchingNotes = useMemo(() => {
    const q = linkQuery.trim().toLowerCase();
    if (!q) {
      return [];
    }
    const results: Array<{ display: string; value: string }> = [];
    for (const raw of availableNotes) {
      const path = typeof raw === "string" ? raw : raw.path;
      const aliases = typeof raw === "string" ? [] : (raw.aliases ?? []);
      if (linkedNotes.includes(path)) {
        continue;
      }
      if (path.toLowerCase().includes(q)) {
        results.push({ display: path, value: path });
        if (results.length >= 8) break;
      }
      for (const rawAlias of aliases) {
        const alias = rawAlias.trim();
        if (!alias) continue;
        const value = `${path}|${alias}`;
        if (linkedNotes.includes(value)) continue;
        if (alias.toLowerCase().includes(q)) {
          results.push({ display: `${alias} (${path})`, value });
          if (results.length >= 8) break;
        }
      }
      if (results.length >= 8) break;
    }
    return results;
  }, [availableNotes, linkQuery, linkedNotes]);

  if (!isOpen) {
    return null;
  }

  const addLinkedNote = (note: string) => {
    const trimmed = note.trim();
    if (!trimmed) {
      return;
    }
    setLinkedNotes((prev) => (prev.includes(trimmed) ? prev : [...prev, trimmed]));
    setLinkQuery("");
  };

  const removeLinkedNote = (note: string) => {
    setLinkedNotes((prev) => prev.filter((item) => item !== note));
  };

  const submitCapture = async () => {
    const trimmed = text.trim();
    if (!trimmed) {
      return;
    }
    setIsSubmitting(true);
    setSubmitError(null);
    try {
      await onSubmit({
        mode: "event",
        text: trimmed,
        linkedNotes,
        category: undefined,
        due: undefined,
      });
      setText("");
      setLinkQuery("");
      setLinkedNotes([]);
      onClose();
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : "Failed to create event");
    } finally {
      setIsSubmitting(false);
    }
  };

  const handleFormSubmit = (e: FormEvent) => {
    e.preventDefault();
    void submitCapture();
  };

  const handleDialogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    }
  };

  const handleInputKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey || !e.shiftKey)) {
      e.preventDefault();
      void submitCapture();
    }
  };

  const handleLinkInputKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown" && matchingNotes.length > 0) {
      e.preventDefault();
      setActiveOptionIdx((prev) => (prev + 1) % matchingNotes.length);
      return;
    }
    if (e.key === "ArrowUp" && matchingNotes.length > 0) {
      e.preventDefault();
      setActiveOptionIdx((prev) => (prev - 1 + matchingNotes.length) % matchingNotes.length);
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      if (matchingNotes.length > 0) {
        const chosen = matchingNotes[activeOptionIdx] ?? matchingNotes[0];
        addLinkedNote(chosen.value);
        setActiveOptionIdx(0);
      } else if (linkQuery.trim()) {
        addLinkedNote(linkQuery.trim());
      }
    }
  };

  return (
    <div className="bd-modal-backdrop" onKeyDown={handleDialogKeyDown}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="New Event"
        className="bd-modal-dialog"
      >
        <div className="bd-daily-card-header">
          <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-warning-text, #e5c07b)" }}>
            New Event
          </span>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close New Event"
            onClick={onClose}
          >
            <ThemeIcon name="close" size={14} />
          </button>
        </div>

        <form onSubmit={handleFormSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
          <input
            type="text"
            className="bd-input"
            aria-label="Event subject"
            placeholder="Event subject..."
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={handleInputKeyDown}
            disabled={isSubmitting}
            autoFocus
          />

          <div style={{ display: "flex", flexDirection: "column", gap: "6px" }}>
            <div style={{ display: "flex", gap: "6px" }}>
              <input
                type="text"
                className="bd-input"
                aria-label="Link note"
                placeholder="Link a note (type to search)..."
                value={linkQuery}
                onChange={(e) => {
                  setLinkQuery(e.target.value);
                  setActiveOptionIdx(0);
                }}
                onKeyDown={handleLinkInputKeyDown}
                disabled={isSubmitting}
                style={{ flex: 1 }}
              />
              {linkQuery.trim() ? (
                <button
                  type="button"
                  className="bd-btn"
                  onClick={() => addLinkedNote(matchingNotes[0]?.value ?? linkQuery.trim())}
                >
                  + Link
                </button>
              ) : null}
            </div>

            {matchingNotes.length > 0 ? (
              <div
                role="listbox"
                aria-label="Matching notes"
                style={{
                  display: "flex",
                  flexDirection: "column",
                  gap: "2px",
                  maxHeight: "140px",
                  overflowY: "auto",
                  background: "var(--bd-bg-app, #181a1f)",
                  border: "1px solid var(--bd-border-strong, #3e4451)",
                  borderRadius: "4px",
                  padding: "4px",
                }}
              >
                {matchingNotes.map((item, idx) => {
                  const isActive = idx === activeOptionIdx;
                  return (
                    <button
                      key={item.value}
                      type="button"
                      role="option"
                      aria-selected={isActive}
                      className={`bd-btn${isActive ? " bd-btn-primary" : ""}`}
                      style={{
                        textAlign: "left",
                        justifyContent: "flex-start",
                        background: isActive ? "var(--bd-bg-active, rgba(97, 175, 239, 0.25))" : "transparent",
                        border: isActive ? "1px solid var(--bd-link-color, #61afef)" : "1px solid transparent",
                        color: isActive ? "var(--bd-text-strong, #ffffff)" : "var(--bd-text, #dcdfe4)",
                      }}
                      onMouseEnter={() => setActiveOptionIdx(idx)}
                      onClick={() => addLinkedNote(item.value)}
                    >
                      {item.display}
                    </button>
                  );
                })}
              </div>
            ) : null}

            {linkedNotes.length > 0 ? (
              <div className="bd-feature-controls">
                {linkedNotes.map((note) => (
                  <button
                    key={note}
                    type="button"
                    className="bd-btn bd-btn-primary"
                    title="Click to remove link"
                    onClick={() => removeLinkedNote(note)}
                  >
                    [[{note}]] ×
                  </button>
                ))}
              </div>
            ) : null}
          </div>

          {submitError ? (
            <div role="alert" className="bd-alert-error">
              {submitError}
            </div>
          ) : null}

          <div className="bd-daily-card-header">
            <span style={{ fontSize: "11px", color: "var(--bd-text-faint, #7f848e)" }}>
              Enter / Cmd+Enter to create • Esc to cancel
            </span>
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isSubmitting || !text.trim()}
            >
              Create Event
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
