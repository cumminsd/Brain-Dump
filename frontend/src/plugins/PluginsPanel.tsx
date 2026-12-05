import { useState } from "react";
import type { MindPluginSummary, PluginCapability, PluginInvokeResult } from "./PluginRegistry";

const MAX_DISPLAYED_OUTPUT_CHARS = 16_384;

export interface PluginsPanelProps {
  plugins: MindPluginSummary[];
  onToggleEnabled: (pluginId: string, enabled: boolean) => Promise<void>;
  onGrantCapabilities: (pluginId: string, capabilities: PluginCapability[]) => Promise<void>;
  onInvokePlugin: (pluginId: string, fnName: string, payload: string) => Promise<PluginInvokeResult>;
}

export function PluginsPanel({
  plugins,
  onToggleEnabled,
  onGrantCapabilities,
  onInvokePlugin,
}: PluginsPanelProps) {
  const [busyIds, setBusyIds] = useState<Record<string, boolean>>({});
  const [errorById, setErrorById] = useState<Record<string, string | null>>({});
  const [payloadById, setPayloadById] = useState<Record<string, string>>({});
  const [resultById, setResultById] = useState<Record<string, PluginInvokeResult>>({});

  const runPluginAction = async (pluginId: string, actionLabel: string, fn: () => Promise<void>) => {
    setBusyIds((prev) => ({ ...prev, [pluginId]: true }));
    setErrorById((prev) => ({ ...prev, [pluginId]: null }));
    try {
      await fn();
    } catch (err) {
      console.error(`[PluginsPanel] ${actionLabel} failed for "${pluginId}"`, err);
      setErrorById((prev) => ({
        ...prev,
        [pluginId]: err instanceof Error ? err.message : `Failed to ${actionLabel}`,
      }));
    } finally {
      setBusyIds((prev) => ({ ...prev, [pluginId]: false }));
    }
  };

  const toggleCapability = (plugin: MindPluginSummary, cap: PluginCapability) =>
    runPluginAction(plugin.id, "update capabilities", async () => {
      const has = plugin.grantedCapabilities.includes(cap);
      const next = has
        ? plugin.grantedCapabilities.filter((c) => c !== cap)
        : [...plugin.grantedCapabilities, cap];
      await onGrantCapabilities(plugin.id, next);
    });

  const handleToggleEnabled = (plugin: MindPluginSummary) =>
    runPluginAction(plugin.id, "update plugin state", async () => {
      await onToggleEnabled(plugin.id, !plugin.enabled);
    });

  const handleInvoke = (plugin: MindPluginSummary) =>
    runPluginAction(plugin.id, "invoke plugin", async () => {
      const payload = Object.hasOwn(payloadById, plugin.id) ? payloadById[plugin.id] : "";
      const res = await onInvokePlugin(plugin.id, "run", payload);
      setResultById((prev) => ({ ...prev, [plugin.id]: res }));
    });

  return (
    <section aria-label="WASM Plugins" style={{ display: "grid", gap: "10px" }}>
      <h3 style={{ margin: 0, fontSize: "13px", fontWeight: 600 }}>WASM Plugins</h3>

      {plugins.length === 0 ? (
        <p style={{ margin: 0, fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>
          No WASM plugins installed in <code>.braindump/plugins/</code>.
        </p>
      ) : (
        plugins.map((plugin) => {
          const isBusy = Object.hasOwn(busyIds, plugin.id) ? busyIds[plugin.id] : false;
          const pluginError = Object.hasOwn(errorById, plugin.id) ? errorById[plugin.id] : null;
          const payloadValue = Object.hasOwn(payloadById, plugin.id) ? payloadById[plugin.id] : "";
          const result = Object.hasOwn(resultById, plugin.id) ? resultById[plugin.id] : undefined;
          const rawOutput = result?.output ?? "";
          const truncatedOutput =
            rawOutput.length > MAX_DISPLAYED_OUTPUT_CHARS
              ? `${rawOutput.slice(0, MAX_DISPLAYED_OUTPUT_CHARS)}\n… [truncated ${rawOutput.length - MAX_DISPLAYED_OUTPUT_CHARS} chars]`
              : rawOutput;
          return (
            <div
              key={plugin.id}
              style={{
                padding: "10px",
                borderRadius: "6px",
                border: "1px solid var(--bd-border, #333842)",
                background: "var(--bd-bg-elevated, #1e222a)",
                display: "grid",
                gap: "8px",
              }}
            >
              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: "8px" }}>
                <div>
                  <strong style={{ fontSize: "12.5px" }}>{plugin.name}</strong>{" "}
                  <span style={{ fontSize: "11px", color: "var(--bd-text-muted, #9da5b4)" }}>v{plugin.version}</span>
                </div>
                <label style={{ display: "inline-flex", alignItems: "center", gap: "6px", fontSize: "12px" }}>
                  <input
                    type="checkbox"
                    aria-label={`Enable ${plugin.name}`}
                    checked={plugin.enabled}
                    disabled={isBusy}
                    onChange={() => void handleToggleEnabled(plugin)}
                  />
                  Enabled
                </label>
              </div>

              {plugin.description && (
                <p style={{ margin: 0, fontSize: "12px", color: "var(--bd-text-muted, #9da5b4)" }}>{plugin.description}</p>
              )}

              {pluginError && (
                <div
                  role="alert"
                  style={{
                    padding: "6px 8px",
                    borderRadius: "5px",
                    background: "var(--bd-danger-bg, rgba(224, 108, 117, 0.14))",
                    border: "1px solid var(--bd-danger-border, #e06c75)",
                    color: "var(--bd-danger-text, #f28b94)",
                    fontSize: "12px",
                  }}
                >
                  {pluginError}
                </div>
              )}

              {plugin.requestedCapabilities.length > 0 && (
                <div style={{ display: "flex", flexWrap: "wrap", gap: "8px" }}>
                  {plugin.requestedCapabilities.map((cap) => (
                    <label
                      key={cap}
                      style={{ display: "inline-flex", alignItems: "center", gap: "4px", fontSize: "11px" }}
                    >
                      <input
                        type="checkbox"
                        aria-label={`${plugin.name} capability ${cap}`}
                        checked={plugin.grantedCapabilities.includes(cap)}
                        disabled={isBusy}
                        onChange={() => void toggleCapability(plugin, cap)}
                      />
                      <code>{cap}</code>
                    </label>
                  ))}
                </div>
              )}

              <div style={{ display: "flex", gap: "6px" }}>
                <input
                  type="text"
                  className="bd-input"
                  aria-label={`${plugin.name} payload`}
                  placeholder="Optional payload"
                  value={payloadValue}
                  disabled={isBusy}
                  onChange={(e) =>
                    setPayloadById((prev) => ({ ...prev, [plugin.id]: e.target.value }))
                  }
                  style={{ flex: 1, minWidth: 0, fontSize: "12px", padding: "4px 8px" }}
                />
                <button
                  type="button"
                  className="bd-btn"
                  disabled={isBusy || !plugin.enabled}
                  onClick={() => void handleInvoke(plugin)}
                >
                  Run {plugin.name}
                </button>
              </div>

              {result && (
                <pre
                  style={{
                    margin: 0,
                    padding: "6px 8px",
                    borderRadius: "4px",
                    background: "var(--bd-bg-code, #161920)",
                    border: "1px solid var(--bd-border, transparent)",
                    color: "var(--bd-text, inherit)",
                    fontSize: "11px",
                    whiteSpace: "pre-wrap",
                  }}
                >
                  {truncatedOutput || "(empty output)"} ({result.durationMs}ms)
                </pre>
              )}
            </div>
          );
        })
      )}
    </section>
  );
}
