import { describe, expect, it, vi } from "vitest";
import { createDefaultCodeBlockRegistry } from "../blocks/registry";
import { PluginRegistry } from "./PluginRegistry";

describe("PluginRegistry", () => {
  it("registers and disposes rail panels, code block renderers, todo property renderers, slash commands, and status bar items", () => {
    const codeBlocks = createDefaultCodeBlockRegistry();
    const registry = new PluginRegistry(codeBlocks);
    const onChange = vi.fn();
    const unsub = registry.subscribe(onChange);

    const disposeRail = registry.registerRailPanel({
      id: "graph",
      label: "Graph",
      render: () => "GraphView",
    });
    const disposeBlock = registry.registerCodeBlockRenderer("chart", () => null);
    const disposeProp = registry.registerTodoPropertyRenderer("Effort", ({ value }) => `E:${value}`);
    const disposeSlash = registry.registerSlashCommand({
      id: "daily-standup",
      label: "Daily Standup",
      insertText: "## Standup\n- ",
    });
    const disposeStatus = registry.registerStatusBarItem({
      id: "word-count",
      label: "420 words",
    });

    expect(registry.getRailPanels()).toHaveLength(1);
    expect(codeBlocks.hasRenderer("chart")).toBe(true);
    expect(registry.getTodoPropertyRenderer("effort")?.({ todoId: "1", key: "effort", value: "M" })).toBe("E:M");
    expect(registry.getSlashCommands()).toHaveLength(1);
    expect(registry.getStatusBarItems()).toHaveLength(1);
    expect(onChange).toHaveBeenCalledTimes(5);

    disposeRail();
    disposeBlock();
    disposeProp();
    disposeSlash();
    disposeStatus();
    unsub();

    expect(registry.getRailPanels()).toHaveLength(0);
    expect(codeBlocks.hasRenderer("chart")).toBe(false);
    expect(registry.getTodoPropertyRenderer("effort")).toBeUndefined();
    expect(registry.getSlashCommands()).toHaveLength(0);
    expect(registry.getStatusBarItems()).toHaveLength(0);
  });

  it("rejects empty identifiers and unwired codeBlocks", () => {
    const registry = new PluginRegistry();
    expect(() => registry.registerRailPanel({ id: " ", label: "X", render: () => null })).toThrow();
    expect(() => registry.registerTodoPropertyRenderer(" ", () => null)).toThrow();
    expect(() => registry.registerSlashCommand({ id: "", label: "X", insertText: "" })).toThrow();
    expect(() => registry.registerStatusBarItem({ id: "", label: "X" })).toThrow();
    expect(() => registry.registerCodeBlockRenderer("chart", () => null)).toThrow();
  });

  it("guards against stale disposers, respects unsubscribe, and isolates subscriber errors", () => {
    const registry = new PluginRegistry();
    const throwingListener = vi.fn(() => {
      throw new Error("boom");
    });
    const healthyListener = vi.fn();
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});

    const unsubThrow = registry.subscribe(throwingListener);
    const unsubHealthy = registry.subscribe(healthyListener);

    const disposeFirst = registry.registerStatusBarItem({ id: "wc", label: "First" });
    registry.registerStatusBarItem({ id: "wc", label: "Second" });
    expect(healthyListener).toHaveBeenCalledTimes(2);

    // Calling the stale disposer for "First" must NOT remove "Second".
    disposeFirst();
    expect(registry.getStatusBarItems()).toHaveLength(1);
    expect(registry.getStatusBarItems()[0].label).toBe("Second");

    // Unsubscribed listener stops receiving notifications.
    unsubHealthy();
    unsubThrow();
    registry.registerStatusBarItem({ id: "wc2", label: "Third" });
    expect(healthyListener).toHaveBeenCalledTimes(2);

    errSpy.mockRestore();
  });
});
