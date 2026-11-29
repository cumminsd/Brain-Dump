import { useEffect, useState, type FormEvent, type KeyboardEvent } from "react";
import type { QuickCaptureModalProps, QuickCaptureMode } from "./types";

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

export function QuickCaptureModal({
  isOpen,
  onClose,
  onSubmit,
  availableNotes = [],
  availableCategories = [],
  initialMode = "event",
}: QuickCaptureModalProps) {
  const [mode, setMode] = useState<QuickCaptureMode>(initialMode);
  const [text, setText] = useState("");
  const [linkedNotes, setLinkedNotes] = useState<string[]>([]);
  const [category, setCategory] = useState("");
  const [due, setDue] = useState("");
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  useEffect(() => {
    if (isOpen) {
      setMode(initialMode);
      setText("");
      setLinkedNotes([]);
      setCategory("");
      setDue("");
      setSubmitError(null);
    }
  }, [isOpen, initialMode]);

  if (!isOpen) {
    return null;
  }

  const toggleNote = (note: string) => {
    setLinkedNotes((prev) =>
      prev.includes(note) ? prev.filter((item) => item !== note) : [...prev, note],
    );
  };

  const resetForm = () => {
    setText("");
    setLinkedNotes([]);
    setCategory("");
    setDue("");
    setSubmitError(null);
  };

  const submitCapture = async () => {
    const trimmed = text.replace(/[\r\n]+/g, " ").trim();
    if (!trimmed || isSubmitting) {
      return;
    }
    const cleanDue = due.trim();
    if (mode === "todo" && cleanDue && !ISO_DATE_RE.test(cleanDue)) {
      setSubmitError("Due date must use YYYY-MM-DD format");
      return;
    }

    setIsSubmitting(true);
    setSubmitError(null);
    try {
      await onSubmit({
        mode,
        text: trimmed,
        linkedNotes,
        category: category.replace(/[\r\n]+/g, " ").trim() || undefined,
        due: mode === "todo" && cleanDue ? cleanDue : undefined,
      });
      resetForm();
      onClose();
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : "Failed to capture item");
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

  return (
    <div className="bd-modal-backdrop" onKeyDown={handleDialogKeyDown}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Quick Capture"
        className="bd-modal-dialog"
      >
        <div className="bd-daily-card-header">
          <div className="bd-feature-controls">
            <button
              type="button"
              className={`bd-btn${mode === "event" ? " bd-btn-primary" : ""}`}
              aria-pressed={mode === "event"}
              onClick={() => setMode("event")}
            >
              Quick Event
            </button>
            <button
              type="button"
              className={`bd-btn${mode === "todo" ? " bd-btn-primary" : ""}`}
              aria-pressed={mode === "todo"}
              onClick={() => setMode("todo")}
            >
              Quick Todo
            </button>
          </div>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close Quick Capture"
            onClick={onClose}
          >
            ✕
          </button>
        </div>

        <form onSubmit={handleFormSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
          <input
            type="text"
            className="bd-input"
            aria-label="Capture text"
            placeholder={
              mode === "event"
                ? "Log an event note..."
                : "Describe a todo..."
            }
            value={text}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={handleInputKeyDown}
            disabled={isSubmitting}
            autoFocus
          />

          {availableNotes.length > 0 ? (
            <div className="bd-feature-controls">
              <span style={{ fontSize: "11px", color: "#9da5b4" }}>Link Notes:</span>
              {availableNotes.map((note) => {
                const selected = linkedNotes.includes(note);
                return (
                  <button
                    key={note}
                    type="button"
                    className={`bd-btn${selected ? " bd-btn-primary" : ""}`}
                    aria-pressed={selected}
                    onClick={() => toggleNote(note)}
                  >
                    [[{note}]]
                  </button>
                );
              })}
            </div>
          ) : null}

          <div className="bd-feature-controls">
            {availableCategories.length > 0 ? (
              <select
                className="bd-select"
                aria-label="Category"
                value={category}
                onChange={(e) => setCategory(e.target.value)}
              >
                <option value="">No category</option>
                {availableCategories.map((cat) => (
                  <option key={cat} value={cat}>
                    {cat}
                  </option>
                ))}
              </select>
            ) : null}

            {mode === "todo" ? (
              <input
                type="date"
                className="bd-input"
                aria-label="Due date"
                value={due}
                onChange={(e) => setDue(e.target.value)}
              />
            ) : null}
          </div>

          {submitError ? (
            <div role="alert" className="bd-alert-error">
              {submitError}
            </div>
          ) : null}

          <div className="bd-daily-card-header">
            <span style={{ fontSize: "11px", color: "#7f848e" }}>
              Enter / Cmd+Enter to capture • Esc to cancel
            </span>
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isSubmitting || !text.trim()}
            >
              Capture
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
