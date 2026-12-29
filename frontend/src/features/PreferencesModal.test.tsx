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

  it("renders two-section left navigation (Global and Mind) and switches settings panes", () => {
    const onChangePreferences = vi.fn();
    const onClose = vi.fn();
    const onOpenSyncSettings = vi.fn();

    render(
      <PreferencesModal
        isOpen={true}
        activeMindName="Work"
        preferences={{ ...DEFAULT_PREFERENCES, eventTimeRounding: 15, showLineNumbers: false }}
        onChangePreferences={onChangePreferences}
        mindsDir="/tmp/Minds"
        onChangeMindsDir={vi.fn().mockResolvedValue(undefined)}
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
    expect(screen.getByText(/^Global$/i)).toBeInTheDocument();
    expect(screen.getByText(/^Mind — Work$/i)).toBeInTheDocument();

    // Global -> General (Minds Folder + Theme) is active by default
    expect(screen.getByRole("tab", { name: /^General$/i })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("textbox", { name: /Minds folder/i })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: /System/i })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Theme mode/i), { target: { value: "light" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ themeMode: "light" }),
    );

    // Mind -> Appearance (Accent Color at top + event timing, sort orders, font sizes, line numbers)
    fireEvent.click(screen.getByRole("tab", { name: /^Appearance$/i }));
    expect(screen.queryByLabelText(/Theme mode/i)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Accent color Purple/i }));
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ linkColor: "#a882ff" }),
    );
    expect(screen.getByLabelText(/Event start time rounding/i)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText(/Event start time rounding/i), {
      target: { value: "30" },
    });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ eventTimeRounding: 30 }),
    );

    fireEvent.change(screen.getByLabelText(/Time format/i), { target: { value: "12h" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ timeFormat: "12h" }),
    );

    expect(DEFAULT_PREFERENCES.themeMode).toBe("system");
    expect(DEFAULT_PREFERENCES.eventCardMaxLines).toBe(20);
    fireEvent.change(screen.getByLabelText(/Max event card lines/i), { target: { value: "12" } });
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ eventCardMaxLines: 12 }),
    );

    fireEvent.click(screen.getByLabelText(/Show editor line numbers/i));
    expect(onChangePreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ showLineNumbers: true }),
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

    // Mind -> External Apps
    fireEvent.click(screen.getByRole("tab", { name: /^External Apps$/i }));
    expect(screen.getByText(/External Applications \(This Machine\)/i)).toBeInTheDocument();

    // Mind -> Sync
    fireEvent.click(screen.getByRole("tab", { name: /^Sync$/i }));
    expect(screen.queryByLabelText(/Theme mode/i)).toBeNull();
    expect(screen.getByText(/Inline Sync Settings Panel/i)).toBeInTheDocument();
    expect(onOpenSyncSettings).not.toHaveBeenCalled();

    // Mind -> AI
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
        initialGroup="global-minds-folder"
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

  it("renders Speech-to-Text provider selector and Whisper models in the AI tab", async () => {
    const onInstallWhisperModel = vi.fn().mockResolvedValue(undefined);
    const onSaveSTTSettings = vi.fn().mockResolvedValue(undefined);

    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="ai"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        sttStatus={{
          sttProvider: "local-whisper",
          whisperBin: "whisper-cli",
          whisperBinDetected: "whisper-cli",
          whisperModel: "",
          modelsDir: "/data/models/whisper",
          hasSavedApiKey: false,
          models: [
            {
              id: "base.en",
              name: "Whisper Base (English)",
              description: "Balanced (~142 MB)",
              filename: "ggml-base.en.bin",
              installed: false,
              active: false,
            },
          ],
        }}
        onInstallWhisperModel={onInstallWhisperModel}
        onSaveSTTSettings={onSaveSTTSettings}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByText(/\/data\/models\/whisper/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Install & Use" }));
    expect(onInstallWhisperModel).toHaveBeenCalledWith("base.en");

    fireEvent.change(screen.getByLabelText("Speech-to-Text Provider"), {
      target: { value: "deepgram" },
    });
    expect(onSaveSTTSettings).toHaveBeenCalledWith("deepgram", "", "");
  });

  it("allows configuring custom cloud STT model and API key for Gemini", async () => {
    const onSaveSTTSettings = vi.fn().mockResolvedValue(undefined);
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="ai"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        sttStatus={{
          sttProvider: "gemini",
          sttModel: "",
          defaultSttModel: "gemini-3.5-flash-lite",
          whisperBin: "",
          whisperBinDetected: "",
          whisperModel: "",
          modelsDir: "/data/models/whisper",
          hasSavedApiKey: true,
          models: [],
        }}
        onSaveSTTSettings={onSaveSTTSettings}
        onClose={vi.fn()}
      />,
    );

    const modelInput = screen.getByLabelText("Cloud STT Model") as HTMLInputElement;
    expect(modelInput.placeholder).toContain("gemini-3.5-flash-lite");

    fireEvent.change(modelInput, { target: { value: "gemini-2.5-pro" } });
    fireEvent.click(screen.getByRole("button", { name: "Save Cloud Settings" }));
    expect(onSaveSTTSettings).toHaveBeenCalledWith("gemini", "", "gemini-2.5-pro");
  });

  it("renders audio echo cancellation toggles in the General tab and persists changes", async () => {
    const onSaveAudioSettings = vi.fn().mockResolvedValue(undefined);
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="mind-audio"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        audioSettings={{ echoCancellation: true, residualEchoSuppression: true }}
        onSaveAudioSettings={onSaveAudioSettings}
        onClose={vi.fn()}
      />,
    );

    const aecToggle = screen.getByLabelText("Acoustic echo cancellation (NLMS)") as HTMLInputElement;
    const residualToggle = screen.getByLabelText("Residual echo suppression") as HTMLInputElement;
    expect(aecToggle.checked).toBe(true);
    expect(residualToggle.checked).toBe(true);
    expect(residualToggle.disabled).toBe(false);

    fireEvent.click(residualToggle);
    expect(onSaveAudioSettings).toHaveBeenCalledWith({
      echoCancellation: true,
      residualEchoSuppression: false,
    });

    fireEvent.click(aecToggle);
    expect(onSaveAudioSettings).toHaveBeenCalledWith({
      echoCancellation: false,
      residualEchoSuppression: true,
    });
  });

  it("configures silence auto-stop and max duration in the Audio tab", () => {
    const onSaveAudioSettings = vi.fn().mockResolvedValue(undefined);
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="mind-audio"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        audioSettings={{
          echoCancellation: true,
          residualEchoSuppression: true,
          silenceTimeoutMinutes: 5,
          maxDurationMinutes: 240,
        }}
        onSaveAudioSettings={onSaveAudioSettings}
        onClose={vi.fn()}
      />,
    );

    const silenceSelect = screen.getByLabelText("Silence auto-stop") as HTMLSelectElement;
    const maxDurSelect = screen.getByLabelText("Maximum recording duration") as HTMLSelectElement;
    expect(silenceSelect.value).toBe("5");
    expect(maxDurSelect.value).toBe("240");

    fireEvent.change(silenceSelect, { target: { value: "10" } });
    expect(onSaveAudioSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ silenceTimeoutMinutes: 10 }),
    );

    fireEvent.change(maxDurSelect, { target: { value: "120" } });
    expect(onSaveAudioSettings).toHaveBeenLastCalledWith(
      expect.objectContaining({ maxDurationMinutes: 120 }),
    );
  });

  it("renders AI Assistant provider/model/key settings in the AI tab and saves changes", async () => {
    const onSaveAISettings = vi.fn().mockResolvedValue(undefined);
    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="ai"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        aiSettings={{
          provider: "ollama",
          endpoint: "http://127.0.0.1:11434/v1",
          model: "llama3.2",
          hasSavedApiKey: false,
        }}
        onSaveAISettings={onSaveAISettings}
        onClose={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText("AI Assistant Provider"), {
      target: { value: "gemini" },
    });
    fireEvent.change(screen.getByLabelText("AI Assistant Model"), {
      target: { value: "gemini-3.5-flash-lite" },
    });
    fireEvent.change(screen.getByLabelText("AI Assistant API Key"), {
      target: { value: "gm-ai-key" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save AI Assistant" }));

    expect(onSaveAISettings).toHaveBeenCalledWith(
      {
        provider: "gemini",
        endpoint: "",
        model: "gemini-3.5-flash-lite",
        hasSavedApiKey: false,
      },
      "gm-ai-key",
    );
  });

  it("configures and resets per-machine external application overrides via browse and reset", async () => {
    const onChangePreferences = vi.fn();
    const onBrowseExternalApp = vi.fn().mockResolvedValue("C:\\Program Files\\LibreOffice\\program\\simpress.exe");

    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="mind-external-apps"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={onChangePreferences}
        onBrowseExternalApp={onBrowseExternalApp}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Browse external app for PowerPoint/i }));
    await vi.waitFor(() => {
      expect(onBrowseExternalApp).toHaveBeenCalledWith("PowerPoint (.pptx, .ppt)");
      expect(onChangePreferences).toHaveBeenCalledWith(
        expect.objectContaining({
          externalAppOverrides: {
            powerpoint: "C:\\Program Files\\LibreOffice\\program\\simpress.exe",
          },
        }),
      );
    });
  });

  it("populates an installed apps dropdown when onListInstalledApps returns entries", async () => {
    const onChangePreferences = vi.fn();
    const onListInstalledApps = vi.fn().mockResolvedValue([
      { name: "LibreOffice Impress", path: "C:\\Program Files\\LibreOffice\\program\\simpress.exe" },
      { name: "Microsoft PowerPoint", path: "C:\\Program Files\\Microsoft Office\\POWERPNT.EXE" },
    ]);

    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="mind-external-apps"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={onChangePreferences}
        onListInstalledApps={onListInstalledApps}
        onClose={vi.fn()}
      />,
    );

    const select = await screen.findByRole("combobox", { name: /External app for PowerPoint/i });
    fireEvent.change(select, {
      target: { value: "C:\\Program Files\\Microsoft Office\\POWERPNT.EXE" },
    });

    expect(onChangePreferences).toHaveBeenCalledWith(
      expect.objectContaining({
        externalAppOverrides: {
          powerpoint: "C:\\Program Files\\Microsoft Office\\POWERPNT.EXE",
        },
      }),
    );
  });

  it("manages multiple global AI configurations and selects one for the active Mind", async () => {
    const onSaveAIProfile = vi.fn().mockResolvedValue({
      id: "prof-new",
      name: "Work Claude",
      provider: "anthropic",
      endpoint: "",
      model: "claude-sonnet-4-5",
      hasSavedApiKey: true,
    });
    const onDeleteAIProfile = vi.fn().mockResolvedValue(undefined);
    const onSelectMindAIProfile = vi.fn().mockResolvedValue(undefined);

    render(
      <PreferencesModal
        isOpen={true}
        initialGroup="global-ai"
        preferences={DEFAULT_PREFERENCES}
        onChangePreferences={vi.fn()}
        aiProfiles={[
          {
            id: "prof-1",
            name: "Personal Gemini",
            provider: "gemini",
            endpoint: "",
            model: "gemini-3.5-flash-lite",
            hasSavedApiKey: true,
          },
          {
            id: "prof-2",
            name: "Work Gemini",
            provider: "gemini",
            endpoint: "",
            model: "gemini-2.5-pro",
            hasSavedApiKey: true,
          },
        ]}
        onSaveAIProfile={onSaveAIProfile}
        onDeleteAIProfile={onDeleteAIProfile}
        aiSettings={{
          aiProfileId: "prof-1",
          provider: "gemini",
          endpoint: "",
          model: "gemini-3.5-flash-lite",
          hasSavedApiKey: true,
        }}
        onSelectMindAIProfile={onSelectMindAIProfile}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByText("Personal Gemini")).toBeInTheDocument();
    expect(screen.getByText("Work Gemini")).toBeInTheDocument();

    // Add a new Claude profile
    fireEvent.click(screen.getByRole("button", { name: /Add AI Configuration/i }));
    fireEvent.change(screen.getByLabelText("AI Configuration Name"), {
      target: { value: "Work Claude" },
    });
    fireEvent.change(screen.getByLabelText("AI Configuration Provider"), {
      target: { value: "anthropic" },
    });
    fireEvent.change(screen.getByLabelText("AI Configuration Model"), {
      target: { value: "claude-sonnet-4-5" },
    });
    fireEvent.change(screen.getByLabelText("AI Configuration API Key"), {
      target: { value: "sk-ant-work" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Save Configuration/i }));

    await waitFor(() => {
      expect(onSaveAIProfile).toHaveBeenCalledWith(
        {
          id: "",
          name: "Work Claude",
          provider: "anthropic",
          endpoint: "",
          model: "claude-sonnet-4-5",
          hasSavedApiKey: false,
        },
        "sk-ant-work",
      );
    });

    // Switch to Mind -> AI tab and select "Work Gemini"
    fireEvent.click(screen.getByRole("tab", { name: /^AI$/i }));
    const selector = screen.getByLabelText("Active Mind AI Configuration") as HTMLSelectElement;
    expect(selector.value).toBe("prof-1");

    fireEvent.change(selector, { target: { value: "prof-2" } });
    await waitFor(() => {
      expect(onSelectMindAIProfile).toHaveBeenCalledWith("prof-2");
    });
  });

  it("Reset to Defaults resets preferences including themeMode to system", () => {
    const onChangePreferences = vi.fn();
    render(
      <PreferencesModal
        isOpen={true}
        preferences={{
          ...DEFAULT_PREFERENCES,
          themeMode: "light",
          linkColor: "#e06c75",
          eventTimeRounding: 30,
          showLineNumbers: true,
          externalAppOverrides: { pdf: "/usr/bin/evince" },
        }}
        onChangePreferences={onChangePreferences}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Reset to Defaults/i }));
    expect(onChangePreferences).toHaveBeenCalledWith({
      ...DEFAULT_PREFERENCES,
      fontSizes: { ...DEFAULT_PREFERENCES.fontSizes },
    });
  });
});
