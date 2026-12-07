import { type FormEvent, useEffect, useState } from "react";

export interface MindSummaryItem {
  mindId: string;
  name: string;
  rootDir: string;
  active: boolean;
}

export interface MindManagerModalProps {
  isOpen: boolean;
  minds: MindSummaryItem[];
  activeMindId?: string | null;
  creatingMind: boolean;
  newMindName: string;
  canRename: boolean;
  canDelete: boolean;
  canImportObsidian: boolean;
  onClose: () => void;
  onSwitchMind: (mindId: string) => void | Promise<void>;
  onRenameMind: (mindId: string, newName: string) => void | Promise<void>;
  onDeleteMind: (mindId: string) => void | Promise<void>;
  onCreateMind: (e: FormEvent) => void | Promise<void>;
  onChangeNewMindName: (name: string) => void;
  onOpenImportObsidian: () => void;
}

export function MindManagerModal({
  isOpen,
  minds,
  activeMindId,
  creatingMind,
  newMindName,
  canRename,
  canDelete,
  canImportObsidian,
  onClose,
  onSwitchMind,
  onRenameMind,
  onDeleteMind,
  onCreateMind,
  onChangeNewMindName,
  onOpenImportObsidian,
}: MindManagerModalProps) {
  const [renamingMindId, setRenamingMindId] = useState<string | null>(null);
  const [renameMindValue, setRenameMindValue] = useState("");
  const [confirmDeleteMindId, setConfirmDeleteMindId] = useState<string | null>(null);

  useEffect(() => {
    if (!isOpen) {
      setRenamingMindId(null);
      setRenameMindValue("");
      setConfirmDeleteMindId(null);
    }
  }, [isOpen]);

  if (!isOpen) {
    return null;
  }

  return (
    <div
      className="bd-modal-backdrop"
      onKeyDown={(e) => {
        if (e.key === "Escape" && !creatingMind) {
          onClose();
        }
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Minds"
        className="bd-modal-dialog"
        style={{ width: "min(480px, 92vw)", maxHeight: "82vh", overflowY: "auto" }}
      >
        <div className="bd-daily-card-header">
          <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-text, #dcdfe4)" }}>
            Minds
          </span>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close Minds"
            disabled={creatingMind}
            onClick={onClose}
          >
            ×
          </button>
        </div>

        <div className="bd-todo-group" style={{ gap: "6px" }}>
          <span className="bd-todo-group-header">Select Mind</span>
          {minds.map((m) => {
            const isCurrent = m.mindId === activeMindId;
            const isRenaming = renamingMindId === m.mindId;
            const isConfirmingDelete = confirmDeleteMindId === m.mindId;
            return (
              <div
                key={m.mindId}
                className="bd-daily-card"
                style={{
                  gap: "6px",
                  borderColor: isCurrent
                    ? "var(--bd-link-color, #61afef)"
                    : "var(--bd-border, #2c313a)",
                }}
              >
                {isRenaming ? (
                  <div style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                    <input
                      type="text"
                      className="bd-input"
                      aria-label={`Rename ${m.name} to`}
                      value={renameMindValue}
                      onChange={(e) => setRenameMindValue(e.target.value)}
                      disabled={creatingMind}
                      style={{ flex: 1 }}
                      autoFocus
                    />
                    <button
                      type="button"
                      className="bd-btn bd-btn-primary"
                      disabled={creatingMind || !renameMindValue.trim()}
                      onClick={() => {
                        void Promise.resolve(onRenameMind(m.mindId, renameMindValue)).then(() => {
                          setRenamingMindId(null);
                          setRenameMindValue("");
                        });
                      }}
                    >
                      Save
                    </button>
                    <button
                      type="button"
                      className="bd-btn"
                      disabled={creatingMind}
                      onClick={() => {
                        setRenamingMindId(null);
                        setRenameMindValue("");
                      }}
                    >
                      Cancel
                    </button>
                  </div>
                ) : (
                  <div className="bd-daily-card-header" style={{ gap: "8px" }}>
                    <button
                      type="button"
                      disabled={creatingMind}
                      onClick={() => {
                        onClose();
                        if (!isCurrent) {
                          void onSwitchMind(m.mindId);
                        }
                      }}
                      style={{
                        flex: 1,
                        textAlign: "left",
                        background: "transparent",
                        border: "none",
                        padding: 0,
                        cursor: "pointer",
                        display: "flex",
                        flexDirection: "column",
                        gap: "2px",
                      }}
                    >
                      <span
                        style={{
                          display: "inline-flex",
                          alignItems: "center",
                          gap: "6px",
                          fontWeight: 600,
                          fontSize: "13px",
                          color: "var(--bd-text, #dcdfe4)",
                        }}
                      >
                        <span>{m.name}</span>
                        {isCurrent && <span className="bd-pill">Active</span>}
                      </span>
                      <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #7f848e)" }}>
                        {m.rootDir}
                      </span>
                    </button>
                    <div style={{ display: "flex", gap: "4px", flexShrink: 0 }}>
                      {canRename ? (
                        <button
                          type="button"
                          className="bd-btn"
                          aria-label={`Rename ${m.name}`}
                          disabled={creatingMind}
                          onClick={() => {
                            setConfirmDeleteMindId(null);
                            setRenamingMindId(m.mindId);
                            setRenameMindValue(m.name);
                          }}
                          style={{ fontSize: "11px", padding: "2px 6px" }}
                        >
                          Rename
                        </button>
                      ) : null}
                      {canDelete ? (
                        <button
                          type="button"
                          className="bd-btn"
                          aria-label={`Delete ${m.name}`}
                          disabled={creatingMind}
                          onClick={() => {
                            setRenamingMindId(null);
                            setConfirmDeleteMindId(m.mindId);
                          }}
                          style={{ fontSize: "11px", padding: "2px 6px" }}
                        >
                          Delete
                        </button>
                      ) : null}
                    </div>
                  </div>
                )}
                {isConfirmingDelete && (
                  <div
                    style={{
                      display: "flex",
                      justifyContent: "space-between",
                      alignItems: "center",
                      gap: "8px",
                      paddingTop: "6px",
                      borderTop: "1px solid var(--bd-border, #2c313a)",
                      fontSize: "12px",
                    }}
                  >
                    <span style={{ color: "var(--bd-danger-text, #e06c75)" }}>
                      Delete &ldquo;{m.name}&rdquo; and its files?
                    </span>
                    <div style={{ display: "flex", gap: "6px" }}>
                      <button
                        type="button"
                        className="bd-btn"
                        disabled={creatingMind}
                        onClick={() => setConfirmDeleteMindId(null)}
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        className="bd-btn bd-btn-primary"
                        disabled={creatingMind}
                        onClick={() => {
                          void Promise.resolve(onDeleteMind(m.mindId)).then(() => {
                            setConfirmDeleteMindId(null);
                          });
                        }}
                      >
                        Confirm Delete
                      </button>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>

        <form
          onSubmit={onCreateMind}
          className="bd-todo-group"
          style={{
            gap: "8px",
            borderTop: "1px solid var(--bd-border, #2c313a)",
            paddingTop: "12px",
          }}
        >
          <span className="bd-todo-group-header">Create New Mind</span>
          <label
            htmlFor="bd-create-mind-name"
            style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}
          >
            Mind Name
          </label>
          <div style={{ display: "flex", gap: "8px" }}>
            <input
              id="bd-create-mind-name"
              type="text"
              className="bd-input"
              style={{ flex: 1 }}
              placeholder="Work"
              value={newMindName}
              onChange={(e) => onChangeNewMindName(e.target.value)}
              disabled={creatingMind}
            />
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={creatingMind || !newMindName.trim()}
            >
              {creatingMind ? "Creating..." : "Create Mind"}
            </button>
          </div>
        </form>
        {canImportObsidian && (
          <div
            style={{
              display: "flex",
              justifyContent: "flex-start",
              borderTop: "1px solid var(--bd-border, #2c313a)",
              paddingTop: "10px",
            }}
          >
            <button
              type="button"
              className="bd-btn"
              disabled={creatingMind}
              onClick={() => {
                onClose();
                onOpenImportObsidian();
              }}
            >
              Import Obsidian Vault...
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
