import type { ReactNode } from "react";
import type { CodeBlockRegistry } from "../blocks/registry";
import type { CodeBlockRenderer } from "../blocks/types";

export interface RailPanelExtension {
  id: string;
  label: string;
  iconName?: string;
  render: () => ReactNode;
}

export interface TodoPropertyRendererContext {
  todoId: string;
  key: string;
  value: string;
}

export type TodoPropertyRenderer = (ctx: TodoPropertyRendererContext) => ReactNode;

export interface SlashCommandExtension {
  id: string;
  label: string;
  description?: string;
  insertText: string;
  onExecute?: () => void;
}

export interface StatusBarItemExtension {
  id: string;
  label: string;
  title?: string;
  onClick?: () => void;
}

export type PluginCapability =
  | "mind:read"
  | "mind:write"
  | "search:fts"
  | "events:emit";

export interface MindPluginSummary {
  id: string;
  name: string;
  version: string;
  description?: string;
  enabled: boolean;
  requestedCapabilities: PluginCapability[];
  grantedCapabilities: PluginCapability[];
}

export interface PluginInvokeResult {
  pluginId: string;
  function: string;
  output: string;
  durationMs: number;
}

/**
 * Typed frontend extension slot registry for Activity Rail panels, fenced code
 * block renderers, Todo property renderers, slash commands, and Status Bar items.
 */
export class PluginRegistry {
  private readonly railPanels = new Map<string, RailPanelExtension>();
  private readonly todoPropertyRenderers = new Map<string, TodoPropertyRenderer>();
  private readonly slashCommands = new Map<string, SlashCommandExtension>();
  private readonly statusBarItems = new Map<string, StatusBarItemExtension>();
  private readonly listeners = new Set<() => void>();

  private railPanelsSnapshot: RailPanelExtension[] = [];
  private slashCommandsSnapshot: SlashCommandExtension[] = [];
  private statusBarItemsSnapshot: StatusBarItemExtension[] = [];

  constructor(private readonly codeBlocks?: CodeBlockRegistry) {}

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  private notify(): void {
    this.railPanelsSnapshot = [...this.railPanels.values()];
    this.slashCommandsSnapshot = [...this.slashCommands.values()];
    this.statusBarItemsSnapshot = [...this.statusBarItems.values()];
    for (const listener of this.listeners) {
      try {
        listener();
      } catch (err) {
        console.error("[PluginRegistry] subscriber error", err);
      }
    }
  }

  private registerById<T extends { id: string }>(
    map: Map<string, T>,
    item: T,
    kind: string,
  ): () => void {
    const id = item.id.trim();
    if (!id) throw new Error(`${kind} requires a non-empty id`);
    map.set(id, item);
    this.notify();
    return () => {
      if (map.get(id) === item) {
        map.delete(id);
        this.notify();
      }
    };
  }

  registerRailPanel(panel: RailPanelExtension): () => void {
    return this.registerById(this.railPanels, panel, "Rail panel extension");
  }

  registerCodeBlockRenderer(language: string, renderer: CodeBlockRenderer): () => void {
    if (!this.codeBlocks) {
      throw new Error("CodeBlockRegistry is not wired to PluginRegistry");
    }
    const dispose = this.codeBlocks.registerCodeBlockRenderer(language, renderer);
    this.notify();
    return () => {
      dispose();
      this.notify();
    };
  }

  registerTodoPropertyRenderer(key: string, renderer: TodoPropertyRenderer): () => void {
    const norm = key.trim().toLowerCase();
    if (!norm) throw new Error("Todo property renderer requires a non-empty property key");
    this.todoPropertyRenderers.set(norm, renderer);
    this.notify();
    return () => {
      if (this.todoPropertyRenderers.get(norm) === renderer) {
        this.todoPropertyRenderers.delete(norm);
        this.notify();
      }
    };
  }

  registerSlashCommand(command: SlashCommandExtension): () => void {
    return this.registerById(this.slashCommands, command, "Slash command extension");
  }

  registerStatusBarItem(item: StatusBarItemExtension): () => void {
    return this.registerById(this.statusBarItems, item, "Status bar item extension");
  }

  getRailPanels = (): RailPanelExtension[] => this.railPanelsSnapshot;

  getTodoPropertyRenderer(key: string): TodoPropertyRenderer | undefined {
    return this.todoPropertyRenderers.get(key.trim().toLowerCase());
  }

  getSlashCommands = (): SlashCommandExtension[] => this.slashCommandsSnapshot;

  getStatusBarItems = (): StatusBarItemExtension[] => this.statusBarItemsSnapshot;
}
