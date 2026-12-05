import { useEffect, useRef, useState, type CSSProperties } from "react";
import { ThemeIcon } from "../theme";

export type AIAssistantMode = "Rewrite" | "Summarize" | "Research";

export interface DiffLine {
  kind: "same" | "add" | "del";
  text: string;
}

export interface RewriteResult {
  original: string;
  rewritten: string;
  diffLines: DiffLine[];
}

export interface SummarizeResult {
  summary: string;
  suggestedTodos: string[];
}

export interface ResearchResult {
  notePath: string;
  content: string;
}

export interface AIAssistantPanelProps {
  selectedText?: string;
  activeNotePath?: string;
  onRewrite: (text: string, instruction: string) => Promise<RewriteResult>;
  onApplyRewrite?: (rewritten: string) => void;
  onSummarize: (text: string, extractTodos: boolean) => Promise<SummarizeResult>;
  onResearch: (prompt: string, targetPath: string) => Promise<ResearchResult>;
  onOpenNote?: (path: string) => void;
}

const MODES: AIAssistantMode[] = ["Rewrite", "Summarize", "Research"];

const DIFF_PREFIX: Record<DiffLine["kind"], string> = {
  same: "  ",
  add: "+ ",
  del: "- ",
};

const DIFF_STYLE: Record<DiffLine["kind"], CSSProperties> = {
  same: { color: "var(--bd-text-muted, #abb2bf)" },
  add: { background: "var(--bd-success-bg, #1f3a2d)", color: "var(--bd-success-text, #98c379)" },
  del: { background: "var(--bd-danger-bg, #3b1f24)", color: "var(--bd-danger-text, #e06c75)" },
};

export function AIAssistantPanel({
  selectedText,
  activeNotePath,
  onRewrite,
  onApplyRewrite,
  onSummarize,
  onResearch,
  onOpenNote,
}: AIAssistantPanelProps) {
  const [mode, setMode] = useState<AIAssistantMode>("Rewrite");
  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [sourceText, setSourceText] = useState(selectedText ?? "");
  const userEditedSourceRef = useRef(false);
  const lastNotePathRef = useRef(activeNotePath);
  const [instruction, setInstruction] = useState("");
  const [rewriteResult, setRewriteResult] = useState<RewriteResult | null>(null);

  const [extractTodos, setExtractTodos] = useState(true);
  const [summarizeResult, setSummarizeResult] = useState<SummarizeResult | null>(null);

  const [researchPrompt, setResearchPrompt] = useState("");
  const [targetPath, setTargetPath] = useState("");
  const [researchResult, setResearchResult] = useState<ResearchResult | null>(null);

  useEffect(() => {
    if (lastNotePathRef.current !== activeNotePath) {
      lastNotePathRef.current = activeNotePath;
      userEditedSourceRef.current = false;
    }
    if (selectedText !== undefined && !userEditedSourceRef.current) {
      setSourceText(selectedText);
    }
  }, [activeNotePath, selectedText]);

  const runAction = async (action: () => Promise<void>) => {
    setError(null);
    setIsBusy(true);
    try {
      await action();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsBusy(false);
    }
  };

  const handleModeChange = (nextMode: AIAssistantMode) => {
    setError(null);
    setMode(nextMode);
  };

  return (
    <section className="bd-feature-panel" aria-label="AI Assistant">
      <header className="bd-feature-toolbar">
        <div className="bd-feature-controls">
          <ThemeIcon name="ai" size={15} />
          <strong>AI Assistant</strong>
          {activeNotePath ? <span className="bd-pill">{activeNotePath}</span> : null}
        </div>
        <div className="bd-feature-controls" role="tablist" aria-label="AI Modes">
          {MODES.map((m) => (
            <button
              key={m}
              type="button"
              role="tab"
              aria-selected={mode === m}
              className={`bd-btn${mode === m ? " bd-btn-primary" : ""}`}
              disabled={isBusy}
              onClick={() => handleModeChange(m)}
            >
              {m}
            </button>
          ))}
        </div>
      </header>

      {error ? (
        <div role="alert" className="bd-alert-error">
          <ThemeIcon name="warning" size={13} /> {error}
        </div>
      ) : null}

      {mode === "Rewrite" ? (
        <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
          <label htmlFor="ai-rewrite-text" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
            Source Text
          </label>
          <textarea
            id="ai-rewrite-text"
            className="bd-input"
            rows={4}
            value={sourceText}
            onChange={(e) => {
              userEditedSourceRef.current = true;
              setSourceText(e.target.value);
            }}
            placeholder="Select text in a note or paste here..."
            disabled={isBusy}
          />
          <label htmlFor="ai-rewrite-instruction" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
            Instruction
          </label>
          <input
            id="ai-rewrite-instruction"
            type="text"
            className="bd-input"
            value={instruction}
            onChange={(e) => setInstruction(e.target.value)}
            placeholder="e.g., Make more concise"
            disabled={isBusy}
          />
          <div className="bd-feature-controls">
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              disabled={isBusy}
              onClick={() =>
                void runAction(async () => {
                  const res = await onRewrite(sourceText, instruction);
                  setRewriteResult(res);
                })
              }
            >
              Rewrite
            </button>
          </div>

          {rewriteResult ? (
            <div
              style={{
                background: "var(--bd-bg-elevated, #21252b)",
                border: "1px solid var(--bd-border, #2c313a)",
                borderRadius: "6px",
                padding: "8px 10px",
                display: "flex",
                flexDirection: "column",
                gap: "8px",
              }}
            >
              <strong>Diff Preview</strong>
              <pre
                style={{
                  margin: 0,
                  fontSize: "12px",
                  whiteSpace: "pre-wrap",
                  fontFamily: "monospace",
                }}
              >
                {rewriteResult.diffLines.map((line, idx) => (
                  <div key={idx} style={{ ...DIFF_STYLE[line.kind], padding: "1px 4px" }}>
                    {DIFF_PREFIX[line.kind]}
                    {line.text}
                  </div>
                ))}
              </pre>
              <div className="bd-feature-controls">
                <button
                  type="button"
                  className="bd-btn bd-btn-primary"
                  disabled={isBusy}
                  onClick={() => {
                    onApplyRewrite?.(rewriteResult.rewritten);
                    setRewriteResult(null);
                  }}
                >
                  Accept
                </button>
                <button
                  type="button"
                  className="bd-btn"
                  disabled={isBusy}
                  onClick={() => setRewriteResult(null)}
                >
                  Discard
                </button>
              </div>
            </div>
          ) : null}
        </div>
      ) : null}

      {mode === "Summarize" ? (
        <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
          <label htmlFor="ai-summarize-text" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
            Text to Summarize
          </label>
          <textarea
            id="ai-summarize-text"
            className="bd-input"
            rows={4}
            value={sourceText}
            onChange={(e) => {
              userEditedSourceRef.current = true;
              setSourceText(e.target.value);
            }}
            placeholder="Paste note or event content..."
            disabled={isBusy}
          />
          <label className="bd-feature-controls" style={{ fontSize: "12px" }}>
            <input
              type="checkbox"
              checked={extractTodos}
              onChange={(e) => setExtractTodos(e.target.checked)}
              disabled={isBusy}
            />
            <span>Extract suggested todos</span>
          </label>
          <div className="bd-feature-controls">
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              disabled={isBusy}
              onClick={() =>
                void runAction(async () => {
                  const res = await onSummarize(sourceText, extractTodos);
                  setSummarizeResult(res);
                })
              }
            >
              Summarize
            </button>
          </div>

          {summarizeResult ? (
            <div
              style={{
                background: "var(--bd-bg-elevated, #21252b)",
                border: "1px solid var(--bd-border, #2c313a)",
                borderRadius: "6px",
                padding: "8px 10px",
                display: "flex",
                flexDirection: "column",
                gap: "8px",
              }}
            >
              <strong>Summary</strong>
              <p style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: "12px" }}>
                {summarizeResult.summary}
              </p>
              {summarizeResult.suggestedTodos.length > 0 ? (
                <div>
                  <strong style={{ fontSize: "12px" }}>Suggested Todos</strong>
                  <ul style={{ margin: "4px 0 0", paddingLeft: "18px", fontSize: "12px" }}>
                    {summarizeResult.suggestedTodos.map((todo, idx) => (
                      <li key={idx}>{todo}</li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      ) : null}

      {mode === "Research" ? (
        <div style={{ display: "flex", flexDirection: "column", gap: "8px" }}>
          <label htmlFor="ai-research-prompt" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
            Research Prompt
          </label>
          <textarea
            id="ai-research-prompt"
            className="bd-input"
            rows={3}
            value={researchPrompt}
            onChange={(e) => setResearchPrompt(e.target.value)}
            placeholder="Describe the topic or question to synthesize..."
            disabled={isBusy}
          />
          <label htmlFor="ai-research-target" style={{ fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
            Target Note Path
          </label>
          <input
            id="ai-research-target"
            type="text"
            className="bd-input"
            value={targetPath}
            onChange={(e) => setTargetPath(e.target.value)}
            placeholder="notes/research-topic.md"
            disabled={isBusy}
          />
          <div className="bd-feature-controls">
            <button
              type="button"
              className="bd-btn bd-btn-primary"
              disabled={isBusy}
              onClick={() =>
                void runAction(async () => {
                  const res = await onResearch(researchPrompt, targetPath);
                  setResearchResult(res);
                })
              }
            >
              Synthesize Note
            </button>
          </div>

          {researchResult ? (
            <div
              style={{
                background: "var(--bd-bg-elevated, #21252b)",
                border: "1px solid var(--bd-border, #2c313a)",
                borderRadius: "6px",
                padding: "8px 10px",
                display: "flex",
                flexDirection: "column",
                gap: "6px",
              }}
            >
              <div className="bd-feature-controls" style={{ justifyContent: "space-between" }}>
                <span className="bd-pill">{researchResult.notePath}</span>
                {onOpenNote ? (
                  <button
                    type="button"
                    className="bd-btn"
                    disabled={isBusy}
                    onClick={() => onOpenNote(researchResult.notePath)}
                  >
                    Open Note
                  </button>
                ) : null}
              </div>
              <p style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: "12px" }}>
                {researchResult.content}
              </p>
            </div>
          ) : null}
        </div>
      ) : null}
    </section>
  );
}
