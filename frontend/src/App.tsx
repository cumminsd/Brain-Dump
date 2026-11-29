import { useCallback, useEffect, useMemo, useState } from "react";
import { MarkdownLiveEditor } from "./editor";
import { DocumentViewport, createViewerDeps, detectDocumentKind } from "./viewers";
import { WorkspaceLayout, type WorkspaceTab } from "./workspace";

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
  const [noteBuffers, setNoteBuffers] = useState<Record<string, string>>({});

  const viewerDeps = useMemo(
    () =>
      createViewerDeps(async () => {
        return new ArrayBuffer(0);
      }),
    [],
  );

  const renderTabContent = useCallback(
    (tab: WorkspaceTab) => {
      const kind = detectDocumentKind(tab.uri);
      if (kind !== "unsupported") {
        return (
          <DocumentViewport
            relPath={tab.uri}
            mode="tab"
            deps={viewerDeps}
            onOpenInNewTab={() => undefined}
            onOpenInExternalApp={() => undefined}
            onViewerStateChange={() => undefined}
          />
        );
      }
      const value = noteBuffers[tab.uri] ?? `# ${tab.title}\n`;
      return (
        <MarkdownLiveEditor
          value={value}
          onChange={(next) => {
            setNoteBuffers((prev) => ({ ...prev, [tab.uri]: next }));
          }}
        />
      );
    },
    [noteBuffers, viewerDeps],
  );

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
      renderTabContent={renderTabContent}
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
