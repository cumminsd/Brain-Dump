import { useEffect, useState } from "react";

export interface HealthReport {
  appName: string;
  version: string;
  ready: boolean;
  checkedAt: string;
}

export interface SystemGateway {
  getHealthStatus(): Promise<HealthReport>;
}

export interface AppProps {
  gateway: SystemGateway;
}

export function App({ gateway }: AppProps) {
  const [health, setHealth] = useState<HealthReport | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    gateway
      .getHealthStatus()
      .then((report) => {
        if (active) {
          setHealth(report);
        }
      })
      .catch((err: unknown) => {
        if (active) {
          setError(err instanceof Error ? err.message : "Backend unavailable");
        }
      });
    return () => {
      active = false;
    };
  }, [gateway]);

  return (
    <div className="bd-shell">
      <header className="bd-titlebar" role="banner">
        <strong>Brain Dump</strong>
        <span className="bd-mind-badge">Mind Workspace</span>
      </header>

      <div className="bd-body">
        <nav className="bd-rail" aria-label="Activity Rail">
          <button type="button" title="Explorer" aria-label="Explorer">
            📁
          </button>
          <button type="button" title="Daily Notes" aria-label="Daily Notes">
            📅
          </button>
          <button type="button" title="Todos" aria-label="Todos">
            ☑️
          </button>
          <button type="button" title="Search" aria-label="Search">
            🔍
          </button>
        </nav>

        <main className="bd-workspace">
          <h1>Welcome to Brain Dump</h1>
          <p>Local-first Markdown knowledge, event, and task workspace.</p>
        </main>
      </div>

      <footer className="bd-statusbar">
        <span>
          {error
            ? `Error: ${error}`
            : health?.ready
              ? `Status: Ready (v${health.version})`
              : "Status: Initializing..."}
        </span>
      </footer>
    </div>
  );
}
