import { useEffect, useState } from "react";
import { WorkspaceLayout } from "./workspace";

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

  const params = new URLSearchParams(globalThis.location?.search ?? "");
  const windowId = params.get("windowId") || "main";
  const isDetachedWindow = windowId !== "main";

  return (
    <WorkspaceLayout
      windowId={windowId}
      isDetachedWindow={isDetachedWindow}
      mindName="Work Mind"
      mindPath="~/BrainDumpMinds/Work"
      statusBar={{
        saveState: error ? "unsaved" : health?.ready ? "saved" : "saving",
        walActive: true,
        syncStatus: { state: "disabled", label: "Local Only" },
        openTodoCount: 0,
        assetTrashSummary: "Assets: Clean",
        formatStatus: {
          ok: !error,
          message: error ? `Error: ${error}` : "Format Verified",
        },
      }}
    />
  );
}
