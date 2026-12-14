import { useCallback, useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ThemeIcon } from "../../theme";
import { formatPrintFilename } from "./eventSummary";
import { PrintDocumentView } from "./PrintDocumentView";
import type { DailyPrintMode, NotePrintMode, PrintDocumentTarget } from "./types";
import "./print.css";

export interface PrintDocumentModalProps {
  open: boolean;
  target: PrintDocumentTarget | null;
  onClose: () => void;
  onPrint?: () => void;
  onExportPDF?: (defaultFilename: string, initialDir?: string) => Promise<string | null>;
  lastExportDir?: string;
  onChangeLastExportDir?: (dir: string) => void;
}

const LAST_PDF_DIR_KEY = "braindump.lastPdfExportDir";

function readLastPdfDir(): string {
  try {
    return window.localStorage.getItem(LAST_PDF_DIR_KEY) ?? "";
  } catch {
    return "";
  }
}

function saveLastPdfDir(filePath: string): void {
  const normalized = filePath.replace(/\\/g, "/");
  const idx = normalized.lastIndexOf("/");
  if (idx <= 0) return;
  const dir = filePath.slice(0, idx);
  try {
    window.localStorage.setItem(LAST_PDF_DIR_KEY, dir);
  } catch {
    // Ignore storage quota / restricted context errors.
  }
}

export function PrintDocumentModal({
  open,
  target,
  onClose,
  onPrint = () => window.print(),
  onExportPDF,
  lastExportDir,
  onChangeLastExportDir,
}: PrintDocumentModalProps) {
  const [noteMode, setNoteMode] = useState<NotePrintMode>("note-event-summaries");
  const [dailyMode, setDailyMode] = useState<DailyPrintMode>("full-events");
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState<string | null>(null);
  const modalRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return undefined;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onClose]);

  const handlePrint = useCallback(async () => {
    if (!target || typeof document === "undefined") {
      onPrint();
      return;
    }

    const defaultBase = formatPrintFilename(target);
    if (onExportPDF) {
      setExporting(true);
      setExportError(null);
      try {
        const savedPath = await onExportPDF(`${defaultBase}.pdf`, lastExportDir || readLastPdfDir());
        if (savedPath) {
          saveLastPdfDir(savedPath);
          const normalized = savedPath.replace(/\\/g, "/");
          const idx = normalized.lastIndexOf("/");
          if (idx > 0) {
            onChangeLastExportDir?.(savedPath.slice(0, idx));
          }
          onClose();
        }
      } catch (err) {
        setExportError(err instanceof Error ? err.message : "Failed to export PDF");
      } finally {
        setExporting(false);
      }
      return;
    }

    const previousTitle = document.title;
    document.title = defaultBase;

    let restored = false;
    const restoreTitle = () => {
      if (restored) return;
      restored = true;
      document.title = previousTitle;
      window.removeEventListener("afterprint", restoreTitle);
    };
    window.addEventListener("afterprint", restoreTitle, { once: true });

    try {
      onPrint();
    } catch (err) {
      restoreTitle();
      throw err;
    }
  }, [lastExportDir, onChangeLastExportDir, onClose, onExportPDF, onPrint, target]);

  if (!open || !target) {
    return null;
  }

  const titleLabel =
    target.kind === "daily" ? `Daily Note: ${target.date}` : target.title;

  return (
    <>
      <div
        className="bd-modal-backdrop bd-print-modal-backdrop"
        onClick={(e) => {
          if (e.target === e.currentTarget) onClose();
        }}
      >
        <div
          ref={modalRef}
          className="bd-modal-dialog bd-print-modal"
          role="dialog"
          aria-modal="true"
          aria-label={`Export PDF — ${titleLabel}`}
          tabIndex={-1}
        >
          <header className="bd-modal-header">
            <div style={{ display: "flex", alignItems: "center", gap: "8px" }}>
              <ThemeIcon name="printer" size={16} />
              <h2 className="bd-modal-title">Export / Print PDF — {titleLabel}</h2>
            </div>
            <button
              type="button"
              className="bd-btn"
              aria-label="Close"
              onClick={onClose}
            >
              <ThemeIcon name="close" size={14} />
            </button>
          </header>

          <div className="bd-print-config-bar">
            {target.kind === "note" && (
              <fieldset className="bd-print-radio-group">
                <legend>Note Content</legend>
                <label className="bd-print-radio-option">
                  <input
                    type="radio"
                    name="note-print-mode"
                    value="note-only"
                    checked={noteMode === "note-only"}
                    onChange={() => setNoteMode("note-only")}
                  />
                  Just the note
                </label>
                <label className="bd-print-radio-option">
                  <input
                    type="radio"
                    name="note-print-mode"
                    value="note-event-summaries"
                    checked={noteMode === "note-event-summaries"}
                    onChange={() => setNoteMode("note-event-summaries")}
                  />
                  Note + event summaries
                </label>
                <label className="bd-print-radio-option">
                  <input
                    type="radio"
                    name="note-print-mode"
                    value="note-full-events"
                    checked={noteMode === "note-full-events"}
                    onChange={() => setNoteMode("note-full-events")}
                  />
                  Note + full events
                </label>
              </fieldset>
            )}

            {target.kind === "daily" && (
              <fieldset className="bd-print-radio-group">
                <legend>Daily Note Content</legend>
                <label className="bd-print-radio-option">
                  <input
                    type="radio"
                    name="daily-print-mode"
                    value="event-summaries"
                    checked={dailyMode === "event-summaries"}
                    onChange={() => setDailyMode("event-summaries")}
                  />
                  Event summaries
                </label>
                <label className="bd-print-radio-option">
                  <input
                    type="radio"
                    name="daily-print-mode"
                    value="full-events"
                    checked={dailyMode === "full-events"}
                    onChange={() => setDailyMode("full-events")}
                  />
                  Full events
                </label>
              </fieldset>
            )}

            {target.kind === "event" && (
              <span className="bd-print-event-note">
                Event will print with full header metadata and body.
              </span>
            )}
          </div>

          <div className="bd-print-preview-scroll">
            <PrintDocumentView
              target={target}
              noteMode={noteMode}
              dailyMode={dailyMode}
            />
          </div>

          <footer className="bd-modal-footer">
            {exportError && (
              <span
                role="alert"
                style={{
                  color: "var(--bd-danger-text, #e06c75)",
                  fontSize: "12px",
                  marginRight: "auto",
                }}
              >
                {exportError}
              </span>
            )}
            <button type="button" className="bd-btn" onClick={onClose} disabled={exporting}>
              Cancel
            </button>
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              disabled={exporting}
              onClick={() => void handlePrint()}
            >
              {exporting ? "Saving PDF..." : onExportPDF ? "Save as PDF" : "Print / Save as PDF"}
            </button>
          </footer>
        </div>
      </div>

      {typeof document !== "undefined" &&
        createPortal(
          <div className="bd-print-portal" data-theme="light">
            <PrintDocumentView
              target={target}
              noteMode={noteMode}
              dailyMode={dailyMode}
            />
          </div>,
          document.body,
        )}
    </>
  );
}
