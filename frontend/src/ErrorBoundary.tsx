import { Component, type ErrorInfo, type ReactNode } from "react";

export interface ErrorBoundaryProps {
  children: ReactNode;
  onReset?: () => void;
  onReload?: () => void;
  onError?: (error: Error, info: ErrorInfo) => void;
}

interface ErrorBoundaryState {
  error: Error | null;
}

export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("[ErrorBoundary] Uncaught render error:", error, info);
    this.props.onError?.(error, info);
  }

  private handleReset = (): void => {
    this.setState({ error: null });
    this.props.onReset?.();
  };

  private handleReload = (): void => {
    if (this.props.onReload) {
      this.props.onReload();
      return;
    }
    window.location.reload();
  };

  render(): ReactNode {
    const { error } = this.state;
    if (!error) {
      return this.props.children;
    }

    return (
      <div
        role="alert"
        style={{
          minHeight: "100vh",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          padding: "24px",
          background: "var(--bd-bg-app, #181a1f)",
          color: "var(--bd-text, #dcdfe4)",
        }}
      >
        <div
          style={{
            maxWidth: "460px",
            width: "100%",
            padding: "24px",
            borderRadius: "10px",
            background: "var(--bd-bg-elevated, #21252b)",
            border: "1px solid var(--bd-border-strong, #3e4451)",
            boxShadow: "0 12px 32px rgba(0, 0, 0, 0.35)",
          }}
        >
          <h2 style={{ margin: "0 0 8px", fontSize: "18px", fontWeight: 600 }}>
            Something went wrong
          </h2>
          <p
            style={{
              margin: "0 0 16px",
              fontSize: "13px",
              lineHeight: 1.5,
              color: "var(--bd-text-muted, #abb2bf)",
              wordBreak: "break-word",
            }}
          >
            {error.message || "An unexpected error occurred in the interface."}
          </p>
          <div style={{ display: "flex", gap: "10px", justifyContent: "flex-end" }}>
            <button
              type="button"
              onClick={this.handleReset}
              style={{
                padding: "7px 14px",
                borderRadius: "6px",
                border: "1px solid var(--bd-border-strong, #3e4451)",
                background: "transparent",
                color: "var(--bd-text, #dcdfe4)",
                cursor: "pointer",
                fontSize: "13px",
              }}
            >
              Reset View
            </button>
            <button
              type="button"
              onClick={this.handleReload}
              style={{
                padding: "7px 14px",
                borderRadius: "6px",
                border: "none",
                background: "var(--bd-accent, #61afef)",
                color: "#0f1419",
                fontWeight: 600,
                cursor: "pointer",
                fontSize: "13px",
              }}
            >
              Reload
            </button>
          </div>
        </div>
      </div>
    );
  }
}

export function registerGlobalErrorHandlers(target: Window = window): () => void {
  const onError = (event: ErrorEvent) => {
    console.error("[GlobalError]", event.error ?? event.message);
  };
  const onUnhandledRejection = (event: PromiseRejectionEvent) => {
    console.error("[UnhandledRejection]", event.reason);
  };

  target.addEventListener("error", onError);
  target.addEventListener("unhandledrejection", onUnhandledRejection);

  return () => {
    target.removeEventListener("error", onError);
    target.removeEventListener("unhandledrejection", onUnhandledRejection);
  };
}
