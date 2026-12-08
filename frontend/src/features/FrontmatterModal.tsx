import { useEffect, useState, type FormEvent } from "react";
import { ThemeIcon } from "../theme";

export interface FrontmatterEntry {
  key: string;
  value: string;
}

const FRONTMATTER_RE = /^---\r?\n([\s\S]*?)\r?\n---/;
const LIST_FRONTMATTER_KEYS = new Set(["aliases", "alias", "tags"]);

function formatYamlEntry(key: string, value: string): string {
  if (!value) return `${key}:`;
  if (LIST_FRONTMATTER_KEYS.has(key.toLowerCase()) && value.includes(",") && !/^\[[\s\S]*\]$/.test(value)) {
    const items = value
      .split(",")
      .map((item) => item.trim())
      .filter((item) => item.length > 0);
    if (items.length > 0) {
      return `${key}: [${items.join(", ")}]`;
    }
  }
  return `${key}: ${value}`;
}

function stripYamlFences(raw: string): string {
  return raw
    .replace(/^---\r?\n?/, "")
    .replace(/\r?\n?---\s*$/, "")
    .trim();
}

export function applyRawYaml(markdown: string, rawYamlInput: string): string {
  const { body } = parseFrontmatter(markdown);
  const cleanedYaml = stripYamlFences(rawYamlInput);
  if (cleanedYaml.length === 0) {
    return body.replace(/^\r?\n+/, "");
  }
  const normalizedBody = body.startsWith("\n") || body.startsWith("\r\n") ? body : `\n${body}`;
  return `---\n${cleanedYaml}\n---${normalizedBody}`;
}

export function parseFrontmatter(markdown: string): {
  entries: FrontmatterEntry[];
  body: string;
  hasFrontmatter: boolean;
} {
  const match = markdown.match(FRONTMATTER_RE);
  if (!match) {
    return { entries: [], body: markdown, hasFrontmatter: false };
  }
  const rawYaml = match[1];
  const body = markdown.slice(match[0].length);
  const entries: FrontmatterEntry[] = [];
  for (const line of rawYaml.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const colonIdx = line.indexOf(":");
    if (colonIdx > 0) {
      entries.push({
        key: line.slice(0, colonIdx).trim(),
        value: line.slice(colonIdx + 1).trim(),
      });
    } else if (entries.length > 0 && trimmed.startsWith("- ")) {
      const prev = entries[entries.length - 1];
      const item = trimmed.slice(2).trim();
      prev.value = prev.value ? `${prev.value}, ${item}` : item;
    }
  }
  return { entries, body, hasFrontmatter: true };
}

export function applyFrontmatter(markdown: string, entries: FrontmatterEntry[]): string {
  const { body } = parseFrontmatter(markdown);
  const cleaned = entries
    .map((e) => ({ key: e.key.trim(), value: e.value.trim() }))
    .filter((e) => e.key.length > 0);
  if (cleaned.length === 0) {
    return body.replace(/^\r?\n+/, "");
  }
  const yamlLines = cleaned.map((e) => formatYamlEntry(e.key, e.value));
  const normalizedBody = body.startsWith("\n") || body.startsWith("\r\n") ? body : `\n${body}`;
  return `---\n${yamlLines.join("\n")}\n---${normalizedBody}`;
}

export interface FrontmatterModalProps {
  isOpen: boolean;
  title: string;
  markdown: string;
  onSave: (nextMarkdown: string) => void;
  onClose: () => void;
}

export function isTodosExcluded(entries: FrontmatterEntry[]): boolean {
  for (const entry of entries) {
    const k = entry.key.trim().toLowerCase();
    const v = entry.value.trim().toLowerCase();
    if ((k === "exclude_todos" || k === "ignore_todos") && (v === "true" || v === "1" || v === "yes")) {
      return true;
    }
    if (k === "todos" && (v === "false" || v === "0" || v === "no")) {
      return true;
    }
  }
  return false;
}

export function FrontmatterModal({
  isOpen,
  title,
  markdown,
  onSave,
  onClose,
}: FrontmatterModalProps) {
  const [entries, setEntries] = useState<FrontmatterEntry[]>(() => parseFrontmatter(markdown).entries);
  const [formDirty, setFormDirty] = useState(false);
  const [showYaml, setShowYaml] = useState(false);
  const [rawYamlText, setRawYamlText] = useState("");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!isOpen) return;
    setEntries(parseFrontmatter(markdown).entries);
    setFormDirty(false);
    setShowYaml(false);
    setRawYamlText("");
    setError(null);
  }, [isOpen, markdown]);

  useEffect(() => {
    if (!isOpen) return;
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [isOpen, onClose]);

  if (!isOpen) return null;

  const handleSubmit = (ev: FormEvent) => {
    ev.preventDefault();
    if (showYaml) {
      onSave(applyRawYaml(markdown, rawYamlText));
      onClose();
      return;
    }
    for (const entry of entries) {
      if (entry.key.includes(":") || /[\r\n]/.test(entry.key) || /[\r\n]/.test(entry.value)) {
        setError("Property names cannot contain ':' and values must be single-line.");
        return;
      }
    }
    onSave(applyFrontmatter(markdown, entries));
    onClose();
  };

  const handleToggleShowYaml = (checked: boolean) => {
    setError(null);
    if (checked) {
      const match = !formDirty ? markdown.match(FRONTMATTER_RE) : null;
      if (match) {
        setRawYamlText(match[0]);
      } else {
        const applied = applyFrontmatter(markdown, entries);
        const appliedMatch = applied.match(FRONTMATTER_RE);
        setRawYamlText(appliedMatch ? appliedMatch[0] : "---\n---");
      }
      setShowYaml(true);
    } else {
      const nextMd = applyRawYaml(markdown, rawYamlText);
      setEntries(parseFrontmatter(nextMd).entries);
      setFormDirty(true);
      setShowYaml(false);
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="Properties"
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 1100,
        background: "rgba(0, 0, 0, 0.55)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        padding: "16px",
      }}
    >
      <form
        onSubmit={handleSubmit}
        style={{
          width: "min(480px, 94vw)",
          maxHeight: "84vh",
          overflowY: "auto",
          background: "var(--bd-bg-elevated, #21252b)",
          color: "var(--bd-text, #dcdfe4)",
          border: "1px solid var(--bd-border-strong, #3e4451)",
          borderRadius: "8px",
          padding: "16px",
          display: "flex",
          flexDirection: "column",
          gap: "12px",
          fontSize: "var(--bd-font-size-system, 13px)",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px" }}>
          <h3 style={{ margin: 0, fontSize: "1.05em", color: "var(--bd-text-strong, #ffffff)" }}>
            Properties — {title}
          </h3>
          <div style={{ display: "inline-flex", alignItems: "center", gap: "10px" }}>
            <label
              style={{
                display: "inline-flex",
                alignItems: "center",
                gap: "5px",
                cursor: "pointer",
                color: "var(--bd-text-muted, #9da5b4)",
                fontSize: "0.9em",
              }}
            >
              <input
                type="checkbox"
                checked={showYaml}
                onChange={(ev) => handleToggleShowYaml(ev.target.checked)}
              />
              <span>Show YAML</span>
            </label>
            <button
              type="button"
              aria-label="Close Properties"
              onClick={onClose}
            style={{
              background: "transparent",
              border: "none",
              color: "var(--bd-text-muted, #9da5b4)",
              cursor: "pointer",
              display: "inline-flex",
              alignItems: "center",
            }}
          >
              <ThemeIcon name="close" size={16} />
            </button>
          </div>
        </div>

        {showYaml ? (
          <textarea
            aria-label="Raw YAML frontmatter"
            rows={8}
            value={rawYamlText}
            onChange={(e) => setRawYamlText(e.target.value)}
            spellCheck={false}
            style={{
              width: "100%",
              background: "var(--bd-bg-app, #181a1f)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "8px",
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace",
              fontSize: "0.92em",
              lineHeight: 1.45,
              resize: "vertical",
            }}
          />
        ) : (
        <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
          {entries.length === 0 ? (
            <p style={{ margin: 0, color: "var(--bd-text-muted, #9da5b4)", fontSize: "0.9em" }}>
              No properties yet. Add one below.
            </p>
          ) : (
            entries.map((entry, idx) => {
              const lowerKey = entry.key.trim().toLowerCase();
              const isAliasField = lowerKey === "aliases" || lowerKey === "alias";
              return (
              <div key={idx} style={{ display: "flex", gap: "6px", alignItems: "center" }}>
                <input
                  aria-label={`Property name ${idx + 1}`}
                  type="text"
                  placeholder="key"
                  value={entry.key}
                  onChange={(e) => {
                    setFormDirty(true);
                    setEntries((prev) =>
                      prev.map((item, i) => (i === idx ? { ...item, key: e.target.value } : item)),
                    );
                  }}
                  style={{
                    flex: "0 0 140px",
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "5px 8px",
                    fontSize: "inherit",
                  }}
                />
                <input
                  aria-label={`Property value ${idx + 1}`}
                  type="text"
                  placeholder={isAliasField ? "comma-separated, e.g. Alias 1, Alias 2" : "value"}
                  value={entry.value}
                  onChange={(e) => {
                    setFormDirty(true);
                    setEntries((prev) =>
                      prev.map((item, i) => (i === idx ? { ...item, value: e.target.value } : item)),
                    );
                  }}
                  style={{
                    flex: 1,
                    background: "var(--bd-bg-app, #181a1f)",
                    color: "var(--bd-text, #dcdfe4)",
                    border: "1px solid var(--bd-border-strong, #3e4451)",
                    borderRadius: "4px",
                    padding: "5px 8px",
                    fontSize: "inherit",
                  }}
                />
                <button
                  type="button"
                  aria-label={`Remove property ${idx + 1}`}
                  onClick={() => {
                    setFormDirty(true);
                    setEntries((prev) => prev.filter((_, i) => i !== idx));
                  }}
                  style={{
                    background: "transparent",
                    border: "none",
                    color: "var(--bd-danger-text, #e06c75)",
                    cursor: "pointer",
                    display: "inline-flex",
                    alignItems: "center",
                    padding: "4px",
                  }}
                >
                  <ThemeIcon name="close" size={14} />
                </button>
              </div>
              );
            })
          )}
        </div>
        )}

        {!showYaml && (
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: "8px", flexWrap: "wrap" }}>
          <button
            type="button"
            onClick={() => {
              setFormDirty(true);
              setEntries((prev) => [...prev, { key: "", value: "" }]);
            }}
            style={{
              background: "var(--bd-bg-control, #2c313c)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "5px 10px",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            + Add property
          </button>
          <label
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: "6px",
              cursor: "pointer",
              color: "var(--bd-text, #dcdfe4)",
              fontSize: "0.9em",
            }}
          >
            <input
              type="checkbox"
              checked={isTodosExcluded(entries)}
              onChange={(ev) => {
                const exclude = ev.target.checked;
                setFormDirty(true);
                setEntries((prev) => {
                  const filtered = prev.filter((e) => {
                    const k = e.key.trim().toLowerCase();
                    if (k === "exclude_todos" || k === "ignore_todos") return false;
                    if (k === "todos") {
                      const v = e.value.trim().toLowerCase();
                      return !(v === "false" || v === "0" || v === "no");
                    }
                    return true;
                  });
                  return exclude ? [...filtered, { key: "exclude_todos", value: "true" }] : filtered;
                });
              }}
            />
            <span>Exclude checkboxes from Todo list</span>
          </label>
        </div>
        )}

        {error && (
          <div role="alert" style={{ color: "var(--bd-danger-text, #e06c75)", fontSize: "0.9em" }}>
            {error}
          </div>
        )}

        <div style={{ display: "flex", justifyContent: "flex-end", gap: "8px" }}>
          <button
            type="button"
            onClick={onClose}
            style={{
              background: "var(--bd-bg-control, #2c313c)",
              color: "var(--bd-text, #dcdfe4)",
              border: "1px solid var(--bd-border-strong, #3e4451)",
              borderRadius: "4px",
              padding: "6px 12px",
              cursor: "pointer",
              fontSize: "inherit",
            }}
          >
            Cancel
          </button>
          <button
            type="submit"
            style={{
              background: "var(--bd-link-color, #61afef)",
              color: "var(--bd-btn-primary-text, #111317)",
              border: "none",
              borderRadius: "4px",
              padding: "6px 12px",
              cursor: "pointer",
              fontWeight: 600,
              fontSize: "inherit",
            }}
          >
            Save
          </button>
        </div>
      </form>
    </div>
  );
}
