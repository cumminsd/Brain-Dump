import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  DEFAULT_PREFERENCES,
  PreferencesModal,
  applyPreferencesToDocument,
  loadPreferences,
  resolveThemeMode,
  roundDateToMinutes,
} from "./PreferencesModal";

describe("PreferencesModal & roundDateToMinutes", () => {
  it("rounds dates to the nearest configured minute interval", () => {
    const d = new Date("2026-12-01T12:22:10.000Z");
    expect(roundDateToMinutes(d, 0).toISOString()).toBe("2026-12-01T12:22:10.000Z");
    expect(roundDateToMinutes(d, 10).toISOString()).toBe("2026-12-01T12:20:00.000Z");
    expect(roundDateToMinutes(d, 15).toISOString()).toBe("2026-12-01T12:15:00.000Z");
    expect(roundDateToMinutes(d, 30).toISOString()).toBe("2026-12-01T12:30:00.000Z");
    expect(roundDateToMinutes(d, 60).toISOString()).toBe("2026-12-01T12:00:00.000Z");
  });

  it("renders left navigation groups and switches settings panes in the main area", () => {
    const onChangePreferences = vi.fn();
    const onClose = vi.fn();
    const onOpenSyncSettings = vi.fn();

    render(
      <PreferencesModal
        isOpen={true}
        preferences={{ ...DEFAULT_PREFERENCES, eventTimeRounding: 15, showLineNumbers: false }}
        onChangePreferences={onChangePreferences}
        renderSyncPanel={() => <div>Inline Sync Settings Panel</div>}
        semanticStatus={{
          modelsDir: "/tmp/models",
          activeModelId: "",
          models: [
            {
              id: "all-MiniLM-L6-v2",
              name: "all-MiniLM-L6-v2",
              description: "Fast local embeddings",
              dimensions: 384,
              sizeMb: 23,
              installed: false,
              active: false,
            },
          ],
        }}
        onInstallSemanticModel={vi.fn()}
        onClose={onClose}
      />,
    );

    expect(screen.getByRole("dialog", { name: /Preferences/i })).toBeInTheDocument();
    const nav = screen.getByRole("tablist", { name: /Settings sections/i });
    expect(nav).toBeInTheDocument();

    // General is active by default
    expect(screen.getByRole("tab", { name: /^General$/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByLabelText(/Event start time rounding/i)).toBeInTheDocument();
    expect(screen.queryByLabelText(/Theme mode/i)).toBeNull();

    // Event rounding
    fireEvent.change(screen.getByLabelText(/Event start time rounding/i), {
      target: { value: "30" },
    });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ eventTimeRounding: 30 }),
    );

    // Time format -> 12h
    fireEvent.change(screen.getByLabelText(/Time format/i), { target: { value: "12h" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ timeFormat: "12h" }),
    );

    // Max event card lines (default 20)
    expect(DEFAULT_PREFERENCES.themeMode).toBe("system");
    expect(DEFAULT_PREFERENCES.eventCardMaxLines).toBe(20);
    fireEvent.change(screen.getByLabelText(/Max event card lines/i), { target: { value: "12" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ eventCardMaxLines: 12 }),
    );
    expect(screen.queryByLabelText(/Show editor line numbers/i)).toBeNull();

    // Switch to Appearance group
    fireEvent.click(screen.getByRole("tab", { name: /^Appearance$/i }));
    expect(screen.queryByLabelText(/Event start time rounding/i)).toBeNull();
    expect(screen.getByRole("option", { name: /System/i })).toBeInTheDocument();

    // Line numbers (in Appearance)
    fireEvent.click(screen.getByLabelText(/Show editor line numbers/i));
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ showLineNumbers: true }),
    );

    fireEvent.change(screen.getByLabelText(/Theme mode/i), { target: { value: "light" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ themeMode: "light" }),
    );

    fireEvent.click(screen.getByRole("button", { name: /Link color Purple/i }));
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ linkColor: "#a882ff" }),
    );

    fireEvent.change(screen.getByLabelText(/Tabs font size/i), { target: { value: "14" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({
        fontSizes: expect.objectContaining({ tabs: 14 }),
      }),
    );

    fireEvent.change(screen.getByLabelText(/Document font size/i), { target: { value: "17" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({
        fontSizes: expect.objectContaining({ document: 17 }),
      }),
    );

    fireEvent.change(screen.getByLabelText(/Code block font size/i), { target: { value: "14" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({
        fontSizes: expect.objectContaining({ codeBlock: 14 }),
      }),
    );

    fireEvent.change(screen.getByLabelText(/System font size/i), { target: { value: "15" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({
        fontSizes: expect.objectContaining({ system: 15 }),
      }),
    );

    fireEvent.change(screen.getByLabelText(/Status bar font size/i), { target: { value: "12" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({
        fontSizes: expect.objectContaining({ statusBar: 12 }),
      }),
    );

    // Switch to Sync group
    fireEvent.click(screen.getByRole("tab", { name: /^Sync$/i }));
    expect(screen.queryByLabelText(/Theme mode/i)).toBeNull();
    expect(screen.queryByRole("button", { name: /Import Obsidian Vault/i })).toBeNull();
    expect(screen.queryByRole("button", { name: /Create New Mind/i })).toBeNull();
    expect(screen.getByText(/Inline Sync Settings Panel/i)).toBeInTheDocument();
    expect(onOpenSyncSettings).not.toHaveBeenCalled();

    // Switch to AI group
    fireEvent.click(screen.getByRole("tab", { name: /^AI$/i }));
    expect(screen.getByText(/all-MiniLM-L6-v2/i)).toBeInTheDocument();

    expect(screen.queryByRole("tab", { name: /^Plugins$/i })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Reset to Defaults/i }));
    expect(onChangePreferences).toHaveBeenLastCalledWith(DEFAULT_PREFERENCES);

    fireEvent.click(screen.getByRole("button", { name: /Done/i }));
    expect(onClose).toHaveBeenCalled();
  });

  it("applies CSS custom properties and data-theme to documentElement", () => {
    applyPreferencesToDocument({
      ...DEFAULT_PREFERENCES,
      themeMode: "light",
      linkColor: "#e06c75",
      eventCardMaxLines: 25,
      fontSizes: { tabs: 14, document: 18, codeBlock: 15, system: 16, statusBar: 12 },
    });

    const root = document.documentElement;
    expect(root.dataset.theme).toBe("light");
    expect(root.style.getPropertyValue("--bd-link-color")).toBe("#e06c75");
    expect(root.style.getPropertyValue("--bd-pill-bg")).not.toBe("");
    expect(root.style.getPropertyValue("--bd-pill-text")).not.toBe("");
    expect(root.style.getPropertyValue("--bd-bg-hover")).toBe("#eef2f6");
    expect(root.style.getPropertyValue("--bd-text-strong")).toBe("#0f172a");
    expect(root.style.getPropertyValue("--bd-bg-surface")).toBe("#f1f5f9");
    expect(root.style.getPropertyValue("--bd-bg-panel")).toBe("#ffffff");
    expect(root.style.getPropertyValue("--bd-btn-primary-bg")).toBe("#2563eb");
    expect(root.style.getPropertyValue("--bd-success-bg")).toBe("#dcfce7");
    expect(root.style.getPropertyValue("--bd-warning-text")).toBe("#b45309");
    expect(root.style.getPropertyValue("--bd-token-keyword")).toBe("#7c3aed");
    expect(root.style.getPropertyValue("--bd-event-card-max-lines")).toBe("25");
    expect(root.style.getPropertyValue("--bd-font-size-tabs")).toBe("14px");
    expect(root.style.getPropertyValue("--bd-font-size-document")).toBe("18px");
    expect(root.style.getPropertyValue("--bd-font-size-code")).toBe("15px");
    expect(root.style.getPropertyValue("--bd-font-size-system")).toBe("16px");
    expect(root.style.getPropertyValue("--bd-font-size-status")).toBe("12px");

    applyPreferencesToDocument(DEFAULT_PREFERENCES);
  });

  it("defaults themeMode to system and resolves system preference via matchMedia", () => {
    localStorage.removeItem("braindump.preferences");
    expect(loadPreferences().themeMode).toBe("system");
    expect(resolveThemeMode("light")).toBe("light");
    expect(resolveThemeMode("dark")).toBe("dark");
  });

  it("invokes rebuild index and remove model callbacks in the AI tab", async () => {
    const onRemoveSemanticModel = vi.fn().mockResolvedValue(undefined);
    const onRebuildSemanticIndex = vi.fn().mockResolvedValue(undefined);
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="ai"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        onClose={vi.fn()}
        semanticStatus={{
          activeModelId: "bge-small-en-v1.5",
          modelsDir: "/tmp/models",
          indexing: false,
          models: [
            {
              id: "bge-small-en-v1.5",
              name: "bge-small-en-v1.5",
              description: "Higher retrieval accuracy",
              dimensions: 384,
              sizeMb: 133,
              installed: true,
              active: true,
            },
          ],
        }}
        onSelectSemanticModel={vi.fn()}
        onRemoveSemanticModel={onRemoveSemanticModel}
        onRebuildSemanticIndex={onRebuildSemanticIndex}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Rebuild Index/i }));
    await waitFor(() => expect(onRebuildSemanticIndex).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByRole("button", { name: /^Remove$/i })).not.toBeDisabled());

    fireEvent.click(screen.getByRole("button", { name: /^Remove$/i }));
    await waitFor(() => expect(onRemoveSemanticModel).toHaveBeenCalledWith("bge-small-en-v1.5"));
  });

  it("defaults noteEventsSortOrder to newest and dailyNoteSortOrder to oldest and lets users change them", () => {
    localStorage.removeItem("braindump.preferences");
    const loaded = loadPreferences();
    expect(loaded.noteEventsSortOrder).toBe("newest");
    expect(loaded.dailyNoteSortOrder).toBe("oldest");

    const onChangePreferences = vi.fn();
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="general"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={onChangePreferences}
        onClose={vi.fn()}
      />,
    );

    const noteOrderSelect = screen.getByLabelText("Note events sort order");
    const dailyOrderSelect = screen.getByLabelText("Daily note events sort order");
    expect(noteOrderSelect).toHaveValue("newest");
    expect(dailyOrderSelect).toHaveValue("oldest");

    fireEvent.change(noteOrderSelect, { target: { value: "oldest" } });
    expect(onChangePreferences).toHaveBeenCalledWith(
      expect.objectContaining({ noteEventsSortOrder: "oldest" }),
    );

    fireEvent.change(dailyOrderSelect, { target: { value: "newest" } });
    expect(onChangePreferences).toHaveBeenCalledWith(
      expect.objectContaining({ dailyNoteSortOrder: "newest" }),
    );
  });

  it("prompts to move or keep existing Minds when Minds folder is changed", async () => {
    const onChangeMindsDir = vi.fn().mockResolvedValue(undefined);
    const onBrowseMindsDir = vi.fn().mockResolvedValue("/home/user/NewBrainDump");
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="general"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        mindsDir="/home/user/BrainDump"
        hasExistingMinds={true}
        onBrowseMindsDir={onBrowseMindsDir}
        onChangeMindsDir={onChangeMindsDir}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByLabelText("Minds folder")).toHaveValue("/home/user/BrainDump");
    fireEvent.click(screen.getByRole("button", { name: "Browse Minds Folder" }));

    const moveBtn = await screen.findByRole("button", { name: "Move Existing Minds" });
    fireEvent.click(moveBtn);
    expect(onChangeMindsDir).toHaveBeenCalledWith("/home/user/NewBrainDump", true);
  });
});
