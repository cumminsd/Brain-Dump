import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { PluginsPanel } from "./PluginsPanel";

describe("PluginsPanel", () => {
  it("renders installed plugins, toggles capabilities/enabled state, and runs a plugin", async () => {
    const onToggleEnabled = vi.fn().mockResolvedValue(undefined);
    const onGrantCapabilities = vi.fn().mockResolvedValue(undefined);
    const onInvokePlugin = vi.fn().mockResolvedValue({
      pluginId: "echo",
      function: "run",
      output: "pong",
      durationMs: 2,
    });

    render(
      <PluginsPanel
        plugins={[
          {
            id: "echo",
            name: "Echo Plugin",
            version: "1.0.0",
            description: "Echoes input via wazero",
            enabled: true,
            requestedCapabilities: ["mind:read", "events:emit"],
            grantedCapabilities: ["mind:read"],
          },
        ]}
        onToggleEnabled={onToggleEnabled}
        onGrantCapabilities={onGrantCapabilities}
        onInvokePlugin={onInvokePlugin}
      />,
    );

    expect(screen.getByText("Echo Plugin")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: /Echo Plugin capability events:emit/i }));
    await waitFor(() => {
      expect(onGrantCapabilities).toHaveBeenCalledWith("echo", ["mind:read", "events:emit"]);
    });

    fireEvent.change(screen.getByLabelText(/Echo Plugin payload/i), { target: { value: "ping" } });
    fireEvent.click(screen.getByRole("button", { name: /Run Echo Plugin/i }));

    await waitFor(() => {
      expect(onInvokePlugin).toHaveBeenCalledWith("echo", "run", "ping");
    });
    expect(await screen.findByText(/pong \(2ms\)/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: /Enable Echo Plugin/i }));
    await waitFor(() => {
      expect(onToggleEnabled).toHaveBeenCalledWith("echo", false);
    });
  });

  it("displays an error alert when plugin invocation fails", async () => {
    const onInvokePlugin = vi.fn().mockRejectedValue(new Error("Execution timed out"));

    render(
      <PluginsPanel
        plugins={[
          {
            id: "loop",
            name: "Loop",
            version: "0.1.0",
            enabled: true,
            requestedCapabilities: [],
            grantedCapabilities: [],
          },
        ]}
        onToggleEnabled={vi.fn()}
        onGrantCapabilities={vi.fn()}
        onInvokePlugin={onInvokePlugin}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Run Loop/i }));
    await waitFor(() => {
      expect(screen.getByRole("alert")).toHaveTextContent("Execution timed out");
    });
  });

  it("renders empty state, disabled Run button, capability revocation, busy state, and empty output fallback", async () => {
    const { rerender } = render(
      <PluginsPanel
        plugins={[]}
        onToggleEnabled={vi.fn()}
        onGrantCapabilities={vi.fn()}
        onInvokePlugin={vi.fn()}
      />,
    );
    expect(screen.getByText(/No WASM plugins installed/i)).toBeInTheDocument();

    let resolveInvoke!: (v: { pluginId: string; function: string; output: string; durationMs: number }) => void;
    const onInvokePlugin = vi.fn(
      () =>
        new Promise<{ pluginId: string; function: string; output: string; durationMs: number }>((resolve) => {
          resolveInvoke = resolve;
        }),
    );
    const onGrantCapabilities = vi.fn().mockRejectedValue(new Error("Grant failed"));

    rerender(
      <PluginsPanel
        plugins={[
          {
            id: "alpha",
            name: "Alpha",
            version: "1.0.0",
            enabled: false,
            requestedCapabilities: ["mind:read"],
            grantedCapabilities: ["mind:read"],
          },
          {
            id: "beta",
            name: "Beta",
            version: "1.0.0",
            enabled: true,
            requestedCapabilities: [],
            grantedCapabilities: [],
          },
        ]}
        onToggleEnabled={vi.fn()}
        onGrantCapabilities={onGrantCapabilities}
        onInvokePlugin={onInvokePlugin}
      />,
    );

    expect(screen.getByRole("button", { name: /Run Alpha/i })).toBeDisabled();

    // Unchecking granted capability calls onGrantCapabilities([]) and shows error alert on failure.
    fireEvent.click(screen.getByRole("checkbox", { name: /Alpha capability mind:read/i }));
    await waitFor(() => {
      expect(onGrantCapabilities).toHaveBeenCalledWith("alpha", []);
      expect(screen.getByRole("alert")).toHaveTextContent("Grant failed");
    });

    const runBeta = screen.getByRole("button", { name: /Run Beta/i });
    fireEvent.click(runBeta);
    expect(runBeta).toBeDisabled();

    resolveInvoke({ pluginId: "beta", function: "run", output: "", durationMs: 1 });
    await waitFor(() => {
      expect(screen.getByText(/\(empty output\) \(1ms\)/i)).toBeInTheDocument();
    });
    expect(runBeta).not.toBeDisabled();
  });

  it("truncates oversized plugin output", async () => {
    const huge = "x".repeat(20_000);
    const onInvokePlugin = vi.fn().mockResolvedValue({
      pluginId: "big",
      function: "run",
      output: huge,
      durationMs: 4,
    });
    render(
      <PluginsPanel
        plugins={[
          {
            id: "big",
            name: "Big",
            version: "1.0.0",
            enabled: true,
            requestedCapabilities: [],
            grantedCapabilities: [],
          },
        ]}
        onToggleEnabled={vi.fn()}
        onGrantCapabilities={vi.fn()}
        onInvokePlugin={onInvokePlugin}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Run Big/i }));
    expect(await screen.findByText(/truncated 3616 chars/i)).toBeInTheDocument();
  });
});
