import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { EditorView } from "@codemirror/view";
import { App, type SystemGateway, type WorkspaceGateway } from "./App";
import { DEFAULT_PREFERENCES } from "./features";
import { PluginRegistry } from "./plugins";

describe("Brain Dump Workspace Shell", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("renders Dockview workspace, collapsible rail, and status bar from injected SystemGateway", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    render(<App gateway={fakeGateway} />);

    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Work Mind");
    expect(screen.getByLabelText("Activity Rail")).toBeInTheDocument();
    expect(screen.queryByText(/Format Verified/i)).not.toBeInTheDocument();
    expect(await screen.findByText(/Saved \(WAL Active\)/i)).toBeInTheDocument();
    expect(fakeGateway.getHealthStatus).toHaveBeenCalledTimes(1);
  });

  it("surfaces errors in a dismissible popup instead of the footer status bar", async () => {
    const failingGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockRejectedValue(new Error("backend offline")),
    };

    render(<App gateway={failingGateway} />);

    const dialog = await screen.findByRole("alertdialog", { name: /Error/i });
    expect(dialog).toHaveTextContent(/backend offline/i);
    expect(screen.getByTestId("status-mind-name")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Dismiss error/i }));
    expect(screen.queryByRole("alertdialog", { name: /Error/i })).not.toBeInTheDocument();
  });

  it("renders detached window banner when windowId query parameter is non-main", async () => {
    window.history.replaceState({}, "", "/?windowId=detached-2");
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    try {
      render(<App gateway={fakeGateway} />);
      expect(await screen.findByTestId("secondary-window-banner")).toHaveTextContent(
        /Secondary Window.*\(detached-2\)/i,
      );
    } finally {
      window.history.replaceState({}, "", "/");
    }
  });

  it("routes daily:// and todos://board tabs to DailyNoteView and TodoBoardView", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-28T13:15:00Z",
      }),
    };

    const { container } = render(
      <App
        gateway={fakeGateway}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-daily",
                uri: "daily://2026-11-28",
                title: "2026-11-28",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );
    expect(await screen.findByText("Read-Only")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^Daily Note /i })).toBeInTheDocument();

    // Open Todos board tab via initialPanes and verify TodoBoardView renders
    render(
      <App
        gateway={fakeGateway}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-todos",
                uri: "todos://board",
                title: "Todos",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );
    expect(await screen.findByText(/Work Mind Todos/i)).toBeInTheDocument();
    expect(container).toBeTruthy();
  });

  it("prompts to create first Mind when activeMind is null and creates it on submit", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: null,
        minds: [],
        files: [],
      }),
      createMind: vi.fn().mockResolvedValue({
        activeMind: {
          mindId: "mind-1",
          name: "Personal",
          rootDir: "/tmp/Minds/Personal",
          active: true,
        },
        minds: [
          {
            mindId: "mind-1",
            name: "Personal",
            rootDir: "/tmp/Minds/Personal",
            active: true,
          },
        ],
        files: [{ path: "events", name: "events", isDir: true, isProtectedEvents: true }],
      }),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    const input = await screen.findByLabelText(/Mind Name/i);
    fireEvent.change(input, { target: { value: "Personal" } });
    fireEvent.click(screen.getByRole("button", { name: /Create Mind/i }));

    expect(fakeWorkspace.createMind).toHaveBeenCalledWith("Personal");
    expect(await screen.findByTestId("status-mind-name")).toHaveTextContent("Personal");
  });

  it("loads Mind files, creates a note, and opens Quick Capture via WorkspaceGateway", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: {
          mindId: "mind-1",
          name: "Personal",
          rootDir: "/tmp/Minds/Personal",
          active: true,
        },
        minds: [
          {
            mindId: "mind-1",
            name: "Personal",
            rootDir: "/tmp/Minds/Personal",
            active: true,
          },
        ],
        files: [
          { path: "events", name: "events", isDir: true, isProtectedEvents: true },
          { path: "inbox.md", name: "inbox.md", isDir: false },
        ],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { path: "events", name: "events", isDir: true, isProtectedEvents: true },
        { path: "inbox.md", name: "inbox.md", isDir: false },
        { path: "notes/idea.md", name: "idea.md", isDir: false },
      ]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Inbox\n",
        isEvent: false,
      }),
      createNote: vi.fn().mockResolvedValue({
        relPath: "notes/idea.md",
        title: "idea",
        content: "# idea\n\n",
        isEvent: false,
      }),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn().mockResolvedValue({
        id: "ev-1",
        relPath: "events/2026-11-29T16-00-00.md",
        title: "Standup",
        occurredAt: "2026-11-29T16:00:00Z",
        body: "Standup",
        rawMarkdown: "# Standup\n",
      }),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(await screen.findByRole("button", { name: /inbox\.md/i })).toBeInTheDocument();

    // Create a note via Activity Rail "New Note"
    fireEvent.click(screen.getByRole("button", { name: /^New Note$/i }));
    const noteInput = await screen.findByLabelText(/Note path/i);
    fireEvent.change(noteInput, { target: { value: "notes/idea.md" } });
    fireEvent.click(screen.getByRole("button", { name: /^Create$/i }));

    expect(fakeWorkspace.createNote).toHaveBeenCalledWith("notes/idea.md");

    // Clicking "New Event" creates an event directly with title "New Event" and no dialog
    fireEvent.click(screen.getByRole("button", { name: /New Event/i }));

    await waitFor(() => {
      expect(fakeWorkspace.quickCapture).toHaveBeenCalledWith("New Event", []);
    });
    expect(screen.queryByRole("dialog", { name: /New Event/i })).not.toBeInTheDocument();
  });

  it("flushes pending note edits on unmount instead of dropping them", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: {
          mindId: "mind-1",
          name: "Personal",
          rootDir: "/tmp/Minds/Personal",
          active: true,
        },
        minds: [
          {
            mindId: "mind-1",
            name: "Personal",
            rootDir: "/tmp/Minds/Personal",
            active: true,
          },
        ],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Inbox\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn().mockResolvedValue(undefined),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    const { unmount } = render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /inbox\.md/i }));
    await waitFor(() => {
      expect(fakeWorkspace.readNote).toHaveBeenCalledWith("inbox.md");
    });

    const editor = await screen.findByRole("textbox");
    const cmView = EditorView.findFromDOM(editor);
    expect(cmView).not.toBeNull();
    act(() => {
      cmView!.dispatch({
        changes: { from: 0, to: cmView!.state.doc.length, insert: "# Inbox\nUnsaved edit" },
      });
    });
    unmount();

    expect(fakeWorkspace.saveNote).toHaveBeenCalledWith("inbox.md", "# Inbox\nUnsaved edit");
  });

  it("allows retrying readNote after a transient failure and handles toggleTodo", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const readNote = vi
      .fn()
      .mockRejectedValueOnce(new Error("transient read failure"))
      .mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Recovered\n",
        isEvent: false,
      });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: {
          mindId: "mind-1",
          name: "Personal",
          rootDir: "/tmp/Minds/Personal",
          active: true,
        },
        minds: [
          {
            mindId: "mind-1",
            name: "Personal",
            rootDir: "/tmp/Minds/Personal",
            active: true,
          },
        ],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([
        {
          todoId: "todo-1",
          sourcePath: "inbox.md",
          lineNumber: 2,
          lineFingerprint: "fp-1",
          text: "Ship tests",
          completed: false,
          category: "work",
          dueDate: "",
        },
      ]),
      toggleTodo: vi.fn().mockResolvedValue(undefined),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /inbox\.md/i }));
    await waitFor(() => {
      expect(screen.getByText(/transient read failure/i)).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole("button", { name: /^OK$/i }));

    // Clicking Retry in the tab retries the failed read cleanly.
    fireEvent.click(await screen.findByRole("button", { name: /^Retry$/i }));
    expect(await screen.findByText(/Recovered/i)).toBeInTheDocument();

    // Switch to Todos left pane via Activity Rail and toggle a todo; it refreshes the open note buffer from disk.
    fireEvent.click(screen.getByRole("button", { name: /^Todos$/i }));
    const checkbox = await screen.findByRole("checkbox");
    fireEvent.click(checkbox);
    await waitFor(() => {
      expect(fakeWorkspace.toggleTodo).toHaveBeenCalledWith("inbox.md", 2, "fp-1", true);
    });

    await waitFor(() => {
      expect(readNote).toHaveBeenCalledTimes(3);
    });
  });

  it("opens MigrationWizardModal from Settings, previews, executes, and refreshes state on Open Mind", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const getWorkspaceState = vi
      .fn()
      .mockResolvedValueOnce({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      })
      .mockResolvedValueOnce({
        activeMind: { mindId: "mind-2", name: "Migrated", rootDir: "/tmp/Migrated", active: true },
        minds: [
          { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
          { mindId: "mind-2", name: "Migrated", rootDir: "/tmp/Migrated", active: true },
        ],
        files: [{ path: "Projects/Alpha.md", name: "Alpha.md", isDir: false }],
      });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState,
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Inbox\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      previewObsidianMigration: vi.fn().mockResolvedValue({
        sourceRoot: "/obsidian",
        targetMindName: "Migrated",
        dailyNotesScanned: 1,
        notesScanned: 1,
        plannedEventsCount: 1,
        plannedNotesCount: 1,
        plannedAssetsCount: 0,
        unreferencedAssets: [],
        scratchItems: [],
        warnings: [],
      }),
      executeObsidianMigration: vi.fn().mockResolvedValue({
        mindName: "Migrated",
        mindRoot: "/tmp/Migrated",
        eventsWritten: 1,
        notesWritten: 1,
        assetsCopied: 0,
        verification: {
          passed: true,
          checkedFiles: 2,
          verifiedAssets: 0,
          preservedTodos: 0,
          expectedTodos: 0,
          brokenLinks: [],
          checksumMismatches: [],
          failureReasons: [],
        },
      }),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    // Wait for initial Mind state to finish loading before interacting with the sidebar.
    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(await screen.findByRole("button", { name: /inbox\.md/i })).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("status-mind-name"));
    fireEvent.click(await screen.findByRole("button", { name: /Import Obsidian Vault/i }));

    fireEvent.change(await screen.findByLabelText(/Obsidian Vault Path/i), {
      target: { value: "/obsidian" },
    });
    fireEvent.change(screen.getByLabelText(/New Mind Name/i), {
      target: { value: "Migrated" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Scan Vault \(Dry Run\)/i }));

    fireEvent.click(await screen.findByRole("button", { name: /Import to New Mind/i }));
    fireEvent.click(await screen.findByRole("button", { name: /Open Mind/i }));

    await waitFor(() => {
      expect(getWorkspaceState).toHaveBeenCalledTimes(2);
    });
    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Migrated");
    expect(screen.queryByRole("dialog", { name: /Import Obsidian Vault/i })).not.toBeInTheDocument();
  });

  it("configures Cloud Sync & E2EE, triggers sync, and resolves conflicts via ConflictResolutionModal", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };
    const saveSyncSettings = vi.fn().mockResolvedValue({
      state: "synced",
      label: "Sync Ready",
    });
    const triggerSync = vi.fn().mockResolvedValue({
      status: { state: "conflict", label: "Conflict (1)", pendingCount: 1 },
      conflicts: [
        {
          path: "inbox.md",
          localUpdatedAt: "2026-11-29T20:00:00Z",
          remoteUpdatedAt: "2026-11-29T20:01:00Z",
          localPreview: "Local text",
          remotePreview: "Remote text",
        },
      ],
    });
    const resolveSyncConflicts = vi.fn().mockResolvedValue({
      status: { state: "synced", label: "Synced" },
      conflicts: [],
    });

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Inbox\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getSyncSettings: vi.fn().mockResolvedValue({
        provider: "",
        bucketOrRepo: "",
        regionOrBranch: "",
        prefix: "",
        e2eeEnabled: false,
        hasSavedPassphrase: false,
      }),
      saveSyncSettings,
      detectS3BucketRegion: vi.fn().mockResolvedValue("us-west-2"),
      triggerSync,
      resolveSyncConflicts,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(await screen.findByRole("button", { name: /inbox\.md/i })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    fireEvent.click(await screen.findByRole("tab", { name: /^Sync$/i }));

    fireEvent.change(await screen.findByLabelText(/Sync Provider/i), { target: { value: "s3" } });
    fireEvent.change(screen.getByLabelText(/Bucket Name/i), { target: { value: "my-bucket" } });
    fireEvent.blur(screen.getByLabelText(/Bucket Name/i));
    expect(await screen.findByText(/Region:\s*us-west-2/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));

    await waitFor(() => {
      expect(saveSyncSettings).toHaveBeenCalled();
    });

    // Trigger sync from Status Bar -> opens ConflictResolutionModal on conflict
    fireEvent.click(await screen.findByRole("button", { name: /Sync Ready/i }));
    expect(await screen.findByRole("dialog", { name: /Resolve Sync Conflicts/i })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Apply Resolutions/i }));
    await waitFor(() => {
      expect(resolveSyncConflicts).toHaveBeenCalledWith({ "inbox.md": "keep_local" });
    });
    expect(screen.queryByRole("dialog", { name: /Resolve Sync Conflicts/i })).not.toBeInTheDocument();
  });

  it("integrates RecorderPanel, Status Bar timer, and AIAssistantPanel via WorkspaceGateway", async () => {
    const startRecording = vi.fn().mockResolvedValue({
      active: true,
      assetPath: "assets/audio/2026-11-29T16-00-00.wav",
      eventPath: "events/2026-11-29T16-00.md",
    });
    const stopRecording = vi.fn().mockResolvedValue({
      assetPath: "assets/audio/2026-11-29T16-00-00.wav",
      eventPath: "events/2026-11-29T16-00.md",
      duration: 42_000_000_000,
    });
    const transcribeRecording = vi.fn().mockResolvedValue({
      text: "Hello team",
      provider: "whisper.cpp",
    });
    const aiRewrite = vi.fn().mockResolvedValue({
      original: "# Inbox\n",
      rewritten: "# Inbox (Polished)\n",
      diffLines: [
        { kind: "del", text: "# Inbox" },
        { kind: "add", text: "# Inbox (Polished)" },
      ],
    });

    const mediaGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "inbox",
        content: "# Inbox\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      startRecording,
      stopRecording,
      transcribeRecording,
      aiRewrite,
      aiSummarize: vi.fn().mockResolvedValue({ summary: "Summary", suggestedTodos: [] }),
      aiResearch: vi.fn().mockResolvedValue({ targetNotePath: "research/out.md", content: "# Out" }),
    };

    render(<App gateway={mediaGateway} workspaceGateway={fakeWorkspace} />);
    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    const inboxBtn = await screen.findByRole("button", { name: /inbox\.md/i });
    fireEvent.click(inboxBtn);

    fireEvent.click(screen.getByRole("button", { name: /^Recorder$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /Start Recording/i }));
    await waitFor(() => {
      expect(startRecording).toHaveBeenCalled();
    });
    expect(await screen.findByText("00:00")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Stop Recording/i }));
    await waitFor(() => {
      expect(stopRecording).toHaveBeenCalled();
    });
    expect(await screen.findByText(/00:42/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Transcribe Recording/i }));
    await waitFor(() => {
      expect(transcribeRecording).toHaveBeenCalledWith(
        "assets/audio/2026-11-29T16-00-00.wav",
        "events/2026-11-29T16-00.md",
      );
    });
    expect(await screen.findByText(/Hello team/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /^AI$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /^Rewrite$/i }));
    await waitFor(() => {
      expect(aiRewrite).toHaveBeenCalled();
    });
    fireEvent.click(await screen.findByRole("button", { name: /^Accept$/i }));
  });

  it("reactively renders PluginRegistry status items and wires PluginsPanel in Settings", async () => {
    const registry = new PluginRegistry();
    const listPlugins = vi.fn().mockResolvedValue([
      {
        id: "echo",
        name: "Echo Plugin",
        version: "1.0.0",
        enabled: true,
        requestedCapabilities: ["mind:read"],
        grantedCapabilities: ["mind:read"],
      },
    ]);
    const invokePlugin = vi.fn().mockResolvedValue({
      pluginId: "echo",
      function: "run",
      output: "hello-from-wasm",
      durationMs: 3,
    });

    const pluginGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0",
        ready: true,
        checkedAt: "2026-11-29T16:00:00Z",
      }),
    };

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({ relPath: "inbox.md", title: "inbox", content: "# Inbox", isEvent: false }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-11-29", date: "2026-11-29", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      listPlugins,
      setPluginEnabled: vi.fn().mockResolvedValue(undefined),
      grantPluginCapabilities: vi.fn().mockResolvedValue(undefined),
      invokePlugin,
    };

    render(<App gateway={pluginGateway} workspaceGateway={fakeWorkspace} pluginRegistry={registry} />);
    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(await screen.findByRole("button", { name: /inbox\.md/i })).toBeInTheDocument();

    // Dynamic status bar registration updates App reactively via useSyncExternalStore.
    act(() => {
      registry.registerStatusBarItem({ id: "plug-status", label: "Plugin Active" });
    });
    expect(await screen.findByRole("button", { name: "Plugin Active" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    expect(await screen.findByRole("dialog", { name: /Preferences/i })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: /^Plugins$/i })).not.toBeInTheDocument();
  });

  it("keeps New Note / New Event always visible and applies Preferences rounding and line numbers", async () => {
    globalThis.localStorage?.removeItem("braindump.preferences");
    globalThis.localStorage?.removeItem("braindump.eventTimeRounding");
    globalThis.localStorage?.removeItem("braindump.showLineNumbers");

    const createEvent = vi.fn().mockResolvedValue({
      relPath: "events/2026-12-01T12-15.md",
      occurredAt: "2026-12-01T12:15:00Z",
      title: "New Event",
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true }],
        files: [{ path: "inbox.md", name: "inbox.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "inbox.md", name: "inbox.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({ relPath: "inbox.md", title: "inbox", content: "# Inbox", isEvent: false }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      createEvent,
      getDailyNote: vi.fn().mockResolvedValue({ date: "2026-12-01", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            version: "0.1.0-dev",
            ready: true,
            checkedAt: "2026-12-01T12:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    expect(await screen.findByRole("button", { name: /inbox\.md/i })).toBeInTheDocument();

    // Switch sidebar to Calendar — New Note and New Event must remain visible in the top bar
    fireEvent.click(screen.getByRole("button", { name: /^Calendar$/i }));
    expect(screen.getByRole("button", { name: /New Note/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /New Event/i })).toBeInTheDocument();

    // Clicking Settings opens Preferences popup directly (no sidebar settings panel)
    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    expect(screen.queryByRole("complementary", { name: /settings panel/i })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText(/Theme mode/i), { target: { value: "light" } });
    fireEvent.click(screen.getByRole("tab", { name: /^Appearance$/i }));
    const select = await screen.findByLabelText(/Event start time rounding/i);
    fireEvent.change(select, { target: { value: "15" } });
    fireEvent.click(screen.getByRole("button", { name: /Accent color Purple/i }));
    fireEvent.click(screen.getByRole("button", { name: /Done/i }));

    expect(document.documentElement.dataset.theme).toBe("light");
    expect(document.documentElement.style.getPropertyValue("--bd-link-color")).toBe("#a882ff");

    // Click New Event -> createEvent called with 15-minute-rounded timestamp
    fireEvent.click(screen.getByRole("button", { name: /New Event/i }));
    await waitFor(() => {
      expect(createEvent).toHaveBeenCalledWith(
        "New Event",
        expect.stringMatching(/^\d{4}-\d{2}-\d{2}T\d{2}:(00|15|30|45):00\.000Z$/),
        [],
        "",
      );
    });

    globalThis.localStorage?.removeItem("braindump.preferences");
    globalThis.localStorage?.removeItem("braindump.eventTimeRounding");
    globalThis.localStorage?.removeItem("braindump.showLineNumbers");
    document.documentElement.dataset.theme = "dark";
  });

  it("refreshes an open event buffer when its todo is toggled from TodoBoardView", async () => {
    const eventPath = "events/2026-12-01T14-00.md";
    let eventContent = "---\ntype: event\n---\n\n# Sync\n\n- [ ] Ship fix\n";
    const toggleTodo = vi.fn().mockImplementation(async () => {
      eventContent = "---\ntype: event\n---\n\n# Sync\n\n- [x] Ship fix [completed:: 2026-12-01]\n";
      return {
        todoId: "t-evt-1",
        sourcePath: eventPath,
        lineNumber: 7,
        lineFingerprint: "fp-evt-1",
        text: "Ship fix",
        completed: true,
        sourceKind: "event",
      };
    });
    const readNote = vi.fn().mockImplementation(async (relPath: string) => ({
      relPath,
      title: "2026-12-01T14-00",
      content: eventContent,
      isEvent: true,
    }));

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true }],
        files: [{ path: eventPath, name: "2026-12-01T14-00.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { path: eventPath, name: "2026-12-01T14-00.md", isDir: false },
      ]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn().mockResolvedValue({
        id: "evt-1",
        relPath: eventPath,
        title: "Sync",
        occurredAt: "2026-12-01T14:00:00Z",
        body: "- [ ] Ship fix",
        rawMarkdown: eventContent,
      }),
      getDailyNote: vi.fn().mockResolvedValue({ date: "2026-12-01", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([
        {
          todoId: "t-evt-1",
          sourcePath: eventPath,
          lineNumber: 7,
          lineFingerprint: "fp-evt-1",
          text: "Ship fix",
          completed: false,
          sourceKind: "event",
        },
      ]),
      toggleTodo,
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            version: "0.1.0-dev",
            ready: true,
            checkedAt: "2026-12-01T14:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    // Wait for workspace to finish loading, then create/open the event tab via New Event
    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /New Event/i }));
    await waitFor(() => {
      expect(document.body.textContent).toContain("Ship fix");
    });
    expect(screen.queryByText(/Auto-saved/i)).not.toBeInTheDocument();

    // Open Todo Board in left pane via Activity Rail and check off the todo (no main tab opened)
    fireEvent.click(screen.getByTitle("Todos"));
    expect(screen.queryByTestId("workspace-tab-todos://board")).not.toBeInTheDocument();
    const drawer = screen.getByTestId("left-tool-drawer");
    const checkbox = drawer.querySelector('input[type="checkbox"]')!;
    expect(checkbox).not.toBeNull();
    fireEvent.click(checkbox);

    await waitFor(() => {
      expect(toggleTodo).toHaveBeenCalledWith(eventPath, 7, "fp-evt-1", true);
    });

    // Switch back to the event tab -> updated checked content must be shown
    const tabBtn = screen.getByTestId(`workspace-tab-${eventPath}`).querySelector("button")!;
    fireEvent.click(tabBtn);
    await waitFor(() => {
      expect(document.body.textContent).toContain("completed: 2026-12-01");
    });
  });

  it("reloads other open note buffers when refactor.moved fires after a rename", async () => {
    const moveListeners = new Set<(ev: { oldPath: string; newPath: string }) => void>();
    let linkerContent = "# Linker\n\nSee [[notes/Alpha]].\n";
    const readNote = vi.fn(async (relPath: string) => {
      if (relPath === "notes/Alpha.md") {
        return { relPath, title: "Alpha", content: "# Alpha\n\nBody", isEvent: false };
      }
      if (relPath === "notes/Linker.md") {
        return { relPath, title: "Linker", content: linkerContent, isEvent: false };
      }
      throw new Error(`unexpected readNote: ${relPath}`);
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Minds/Personal", active: true }],
        files: [
          { path: "notes", name: "notes", isDir: true },
          { path: "notes/Alpha.md", name: "Alpha.md", isDir: false },
          { path: "notes/Linker.md", name: "Linker.md", isDir: false },
        ],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { path: "notes", name: "notes", isDir: true },
        { path: "notes/Alpha Prime.md", name: "Alpha Prime.md", isDir: false },
        { path: "notes/Linker.md", name: "Linker.md", isDir: false },
      ]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ date: "2026-12-01", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      subscribeRefactorMoved: vi.fn((handler) => {
        moveListeners.add(handler);
        return () => {
          moveListeners.delete(handler);
        };
      }),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            version: "0.1.0-dev",
            ready: true,
            checkedAt: "2026-12-01T14:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(screen.getByRole("button", { name: /notes/i }));
    fireEvent.click(screen.getByText("Alpha.md"));
    fireEvent.click(screen.getByText("Linker.md"));

    await waitFor(() => {
      const chip = document.querySelector('[data-wikilink-target="notes/Alpha"]');
      expect(chip).not.toBeNull();
      expect(chip?.textContent).toBe("Alpha");
    });

    // Simulate backend refactor.moved after Alpha.md was renamed to Alpha Prime.md
    readNote.mockClear();
    linkerContent = "# Linker\n\nSee [[notes/Alpha Prime]].\n";
    act(() => {
      for (const listener of moveListeners) {
        listener({ oldPath: "notes/Alpha.md", newPath: "notes/Alpha Prime.md" });
      }
    });

    await waitFor(() => {
      expect(screen.getByTestId("workspace-tab-notes/Alpha Prime.md")).toBeInTheDocument();
      const chip = document.querySelector('[data-wikilink-target="notes/Alpha Prime"]');
      expect(chip).not.toBeNull();
      expect(chip?.textContent).toBe("Alpha Prime");
    });
    // Ensure only Linker.md was reloaded (oldPath was never re-read) and no error popup appeared
    expect(readNote).toHaveBeenCalledTimes(1);
    expect(readNote).toHaveBeenCalledWith("notes/Linker.md");
    expect(screen.queryByRole("alertdialog", { name: /Error/i })).not.toBeInTheDocument();
  });

  it("imports dropped image files into assets and inserts a link at the drop location", async () => {
    const importAsset = vi.fn().mockResolvedValue({
      relPath: "assets/images/photo.png",
      category: "images",
      created: true,
      linkMarkdown: "[[assets/images/photo.png]]",
      embedMarkdown: "![[assets/images/photo.png]]",
    });
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Draft.md", name: "Draft.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Draft.md", name: "Draft.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Draft.md",
        title: "Draft",
        content: "# Draft\n\nBody text",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote,
      importAsset,
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T09:50:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByText("Draft.md"));
    const editorContent = await screen.findByText(/Body text/i);
    const cmContent = editorContent.closest(".cm-content") as HTMLElement;
    expect(cmContent).not.toBeNull();

    const imgFile = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "photo.png", {
      type: "image/png",
    });
    const dropEvent = new Event("drop", { bubbles: true, cancelable: true }) as DragEvent;
    Object.defineProperty(dropEvent, "dataTransfer", {
      value: { files: [imgFile], types: ["Files"] },
    });

    await act(async () => {
      cmContent.dispatchEvent(dropEvent);
    });

    expect(dropEvent.defaultPrevented).toBe(true);
    await waitFor(() => {
      expect(importAsset).toHaveBeenCalledWith("photo.png", "iVBORw==");
      expect(cmContent.textContent).toContain("![[assets/images/photo.png]]");
    });
  });

  it("handles native WindowFilesDropped events by inserting asset links into the editor", async () => {
    let filesDroppedListener:
      | ((ev: { windowId: string; x: number; y: number; links: string[]; error?: string }) => void)
      | null = null;
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Draft.md", name: "Draft.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Draft.md", name: "Draft.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Draft.md",
        title: "Draft",
        content: "# Draft\n\nBody text",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      subscribeFilesDropped: vi.fn((handler) => {
        filesDroppedListener = handler;
        return () => {
          filesDroppedListener = null;
        };
      }),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T09:50:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByText("Draft.md"));
    const editorContent = await screen.findByText(/Body text/i);
    const cmContent = editorContent.closest(".cm-content") as HTMLElement;

    act(() => {
      filesDroppedListener?.({
        windowId: "main",
        x: 0,
        y: 0,
        links: [
          "[[assets/images/dropped.png]]",
          "[[assets/pdfs/spec.pdf]]",
          "[[assets/other/archive.zip]]",
        ],
      });
    });

    await waitFor(() => {
      expect(cmContent.textContent).toContain("dropped.png");
      expect(cmContent.textContent).toContain("spec.pdf");
      expect(cmContent.textContent).toContain("[[assets/other/archive.zip]]");
      expect(cmContent.textContent).not.toContain("![[assets/other/archive.zip]]");
    });
  });

  it("inserts dropped asset links on the last line when dropped below the bottom of the document", async () => {
    let filesDroppedListener:
      | ((ev: { windowId: string; x: number; y: number; links: string[]; error?: string }) => void)
      | null = null;
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Draft.md", name: "Draft.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Draft.md", name: "Draft.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Draft.md",
        title: "Draft",
        content: "# Draft\n\nBody text",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      subscribeFilesDropped: vi.fn((handler) => {
        filesDroppedListener = handler;
        return () => {
          filesDroppedListener = null;
        };
      }),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T09:50:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByText("Draft.md"));
    const editorContent = await screen.findByText(/Body text/i);
    const cmContent = editorContent.closest(".cm-content") as HTMLElement;
    const paneEl = screen.getByTestId("workspace-pane-pane-main");

    const rectSpy = vi.spyOn(cmContent, "getBoundingClientRect").mockReturnValue({
      top: 0,
      left: 0,
      right: 500,
      bottom: 100,
      width: 500,
      height: 100,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    const origElementFromPoint = document.elementFromPoint;
    document.elementFromPoint = vi.fn().mockReturnValue(paneEl);
    const origGetClientRects = Range.prototype.getClientRects;
    Range.prototype.getClientRects = (() => []) as unknown as () => DOMRectList;

    try {
      act(() => {
        filesDroppedListener?.({
          windowId: "main",
          x: 200,
          y: 250,
          links: ["[[assets/images/below.png]]"],
        });
      });

      await waitFor(() => {
        expect(cmContent.textContent).toContain("Body text![[assets/images/below.png]]");
      });
    } finally {
      rectSpy.mockRestore();
      document.elementFromPoint = origElementFromPoint;
      Range.prototype.getClientRects = origGetClientRects;
    }
  });

  it("renders ![[assets/images/...]] embeds inline using DocumentViewport and readAssetBase64", async () => {
    const origCreateObjectURL = URL.createObjectURL;
    const origRevokeObjectURL = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn().mockReturnValue("blob:mock-png");
    URL.revokeObjectURL = vi.fn();

    const readAssetBase64 = vi.fn().mockResolvedValue("iVBORw0KGgo=");
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [
          { path: "Gallery.md", name: "Gallery.md", isDir: false },
          { path: "assets/images/pic.png", name: "pic.png", isDir: false },
        ],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { path: "Gallery.md", name: "Gallery.md", isDir: false },
        { path: "assets/images/pic.png", name: "pic.png", isDir: false },
      ]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Gallery.md",
        title: "Gallery",
        content: "# Gallery\n\n![[assets/images/pic.png]]\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      readAssetBase64,
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
    };

    try {
      render(
        <App
          gateway={{
            getHealthStatus: vi.fn().mockResolvedValue({
              appName: "Brain Dump",
              version: "0.1.0",
              ready: true,
              checkedAt: "2026-12-02T11:00:00Z",
            }),
          }}
          workspaceGateway={fakeWorkspace}
        />,
      );

      await screen.findByRole("button", { name: /New Event/i });
      fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
      fireEvent.click(await screen.findByText("Gallery.md"));

      await waitFor(() => {
        expect(readAssetBase64).toHaveBeenCalledWith("assets/images/pic.png");
      });
      const img = (await screen.findByRole("img", { name: /pic\.png/i })) as HTMLImageElement;
      expect(img.src).toBe("blob:mock-png");
    } finally {
      URL.createObjectURL = origCreateObjectURL;
      URL.revokeObjectURL = origRevokeObjectURL;
    }
  });

  it("opens FrontmatterModal from the pane Properties icon and toggles raw Source Mode", async () => {
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Spec.md", name: "Spec.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Spec.md", name: "Spec.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Spec.md",
        title: "Spec",
        content: "---\nstatus: draft\n---\n\n# Spec\n\nBody text",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote,
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T14:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByText("Spec.md"));
    await screen.findByText(/Body text/i);

    // Frontmatter is hidden in Live Preview mode
    expect(screen.queryByText(/status: draft/)).toBeNull();

    // Open FrontmatterModal via pane Properties icon and update property
    fireEvent.click(screen.getByRole("button", { name: /Edit Properties/i }));
    expect(screen.getByRole("dialog", { name: /Properties/i })).toBeInTheDocument();
    fireEvent.change(screen.getByDisplayValue("draft"), { target: { value: "final" } });
    fireEvent.click(screen.getByRole("button", { name: /^Save$/i }));

    // Toggle Source Mode -> raw frontmatter and syntax-highlighted markdown appear in editor
    fireEvent.click(screen.getByRole("button", { name: /Toggle Source Mode/i }));
    expect(await screen.findByText(/status: final/)).toBeInTheDocument();
    const cmContent = document.querySelector(".cm-content");
    expect(cmContent?.textContent).toContain("# Spec");
  });

  it("surfaces signed GitHub Release update badge in status bar and invokes applySignedUpdate", async () => {
    const applySignedUpdate = vi.fn().mockResolvedValue(undefined);
    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-03T08:00:00Z",
          }),
          getUpdateStatus: vi.fn().mockResolvedValue({
            state: "ready_to_apply",
            currentVersion: "v0.1.0",
            latestVersion: "v0.2.0",
          }),
          applySignedUpdate,
        }}
      />,
    );

    const updateBtn = await screen.findByRole("button", { name: /Update v0\.2\.0 Ready/i });
    fireEvent.click(updateBtn);
    await waitFor(() => {
      expect(applySignedUpdate).toHaveBeenCalledTimes(1);
    });
    expect(await screen.findByTestId("status-update-progress")).toHaveTextContent(
      /Reloading v0\.2\.0/i,
    );
    expect(screen.getByTestId("update-reloading-overlay")).toHaveTextContent(
      /Reloading Brain Dump/i,
    );
  });

  it("shows downloading indicator in status bar while signed update is downloading", async () => {
    let emitStatus: ((status: { state: string; currentVersion: string; latestVersion?: string }) => void) | null = null;
    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-03T08:00:00Z",
          }),
          getUpdateStatus: vi.fn().mockResolvedValue({
            state: "up_to_date",
            currentVersion: "v0.1.0",
          }),
          subscribeUpdateStatus: (handler) => {
            emitStatus = handler;
            return () => undefined;
          },
        }}
      />,
    );

    await waitFor(() => {
      expect(emitStatus).not.toBeNull();
    });

    act(() => {
      emitStatus?.({
        state: "downloading",
        currentVersion: "v0.1.0",
        latestVersion: "v0.2.0",
      });
    });

    expect(await screen.findByTestId("status-update-progress")).toHaveTextContent(
      /Downloading v0\.2\.0/i,
    );

    act(() => {
      emitStatus?.({
        state: "ready_to_apply",
        currentVersion: "v0.1.0",
        latestVersion: "v0.2.0",
      });
    });

    expect(await screen.findByRole("button", { name: /Update v0\.2\.0 Ready/i })).toBeInTheDocument();
  });

  it("live-updates Note Events footer cards when an open Event tab is edited", async () => {
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work", rootDir: "/minds/Work", active: true },
        minds: [{ mindId: "m1", name: "Work", rootDir: "/minds/Work", active: true }],
        files: [
          { path: "Notes/Alpha.md", name: "Alpha.md", isDir: false },
          { path: "events/2026-12-03T10-00.md", name: "2026-12-03T10-00.md", isDir: false },
        ],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockImplementation(async (relPath: string) => {
        if (relPath === "Notes/Alpha.md") {
          return {
            relPath,
            title: "Alpha",
            content:
              "# Alpha\n\nBody\n\n<!-- braindump:events:start -->\n## Events\n\n- [[events/2026-12-03T10-00|2026-12-03 10:00 — Sync]]\n<!-- braindump:events:end -->\n",
          };
        }
        return {
          relPath,
          title: "Sync",
          content: "---\ntype: event\ntitle: Sync\n---\n\n# Sync\n\nInitial notes\n",
        };
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      renameNote: vi.fn(),
      deleteFile: vi.fn(),
      quickCapture: vi.fn(),
      createEvent: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      rescheduleEvent: vi.fn(),
      resolveWikiLink: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-03T10:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-note",
                uri: "Notes/Alpha.md",
                title: "Alpha",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
          {
            paneId: "pane-right",
            tabs: [
              {
                tabId: "tab-event",
                uri: "events/2026-12-03T10-00.md",
                title: "2026-12-03T10-00",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/Initial notes/i)).toBeInTheDocument();

    // Edit the Event editor (second CodeMirror .cm-content)
    const editors = document.querySelectorAll(".cm-content");
    expect(editors.length).toBeGreaterThanOrEqual(2);
    const eventEditorView = EditorView.findFromDOM(editors[1] as HTMLElement);
    expect(eventEditorView).not.toBeNull();
    act(() => {
      eventEditorView!.dispatch({
        changes: {
          from: 0,
          to: eventEditorView!.state.doc.length,
          insert: "---\ntype: event\ntitle: Sync\n---\n\n# Sync\n\nLive updated line\n",
        },
      });
    });

    expect(await screen.findByText(/Live updated line/i)).toBeInTheDocument();
  });

  it("live-updates DailyNoteView cards when an open Event tab is edited", async () => {
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work", rootDir: "/minds/Work", active: true },
        minds: [{ mindId: "m1", name: "Work", rootDir: "/minds/Work", active: true }],
        files: [{ path: "events/2026-12-03T10-00.md", name: "2026-12-03T10-00.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "events/2026-12-03T10-00.md",
        title: "Sync",
        content: "---\ntype: event\ntitle: Sync\n---\n\n# Sync\n\nInitial daily notes\n",
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      renameNote: vi.fn(),
      deleteFile: vi.fn(),
      quickCapture: vi.fn(),
      createEvent: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({
        uri: "daily://2026-12-03",
        date: "2026-12-03",
        cards: [
          {
            eventId: "events/2026-12-03T10-00.md",
            eventPath: "events/2026-12-03T10-00.md",
            title: "Sync",
            occurredAt: "2026-12-03T10:00:00",
            body: "Initial daily notes",
          },
        ],
      }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      rescheduleEvent: vi.fn(),
      resolveWikiLink: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-03T10:00:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-daily",
                uri: "daily://2026-12-03",
                title: "2026-12-03",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
          {
            paneId: "pane-right",
            tabs: [
              {
                tabId: "tab-event",
                uri: "events/2026-12-03T10-00.md",
                title: "2026-12-03T10-00",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect((await screen.findAllByText(/Initial daily notes/i)).length).toBeGreaterThanOrEqual(1);
    const cmContent = document.querySelector(".bd-markdown-editor .cm-content") as HTMLElement;
    const eventEditorView = EditorView.findFromDOM(cmContent);
    expect(eventEditorView).not.toBeNull();
    act(() => {
      eventEditorView!.dispatch({
        changes: {
          from: 0,
          to: eventEditorView!.state.doc.length,
          insert: "---\ntype: event\ntitle: Sync\n---\n\n# Sync\n\nLive daily update\n",
        },
      });
    });

    expect((await screen.findAllByText(/Live daily update/i)).length).toBeGreaterThanOrEqual(2);
  });

  it("switches Minds from the Mind selector and clears open tabs and buffers from the previous Mind", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-03T11:00:00Z",
      }),
    };
    const mindA = { mindId: "mind-a", name: "Mind A", rootDir: "/tmp/MindA", active: true };
    const mindB = { mindId: "mind-b", name: "Mind B", rootDir: "/tmp/MindB", active: false };
    const switchMind = vi.fn().mockResolvedValue({
      activeMind: { ...mindB, active: true },
      minds: [
        { ...mindA, active: false },
        { ...mindB, active: true },
      ],
      files: [{ path: "b-note.md", name: "b-note.md", isDir: false }],
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: mindA,
        minds: [mindA, mindB],
        files: [{ path: "a-note.md", name: "a-note.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind,
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockImplementation(async (relPath: string) => ({
        relPath,
        title: relPath.replace(/\.md$/, ""),
        content: relPath === "a-note.md" ? "# From Mind A\n" : "# From Mind B\n",
        isEvent: false,
      })),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-a",
                uri: "a-note.md",
                title: "a-note",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/From Mind A/i)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("status-mind-name"));
    const dialog = await screen.findByRole("dialog", { name: /^Minds$/i });
    fireEvent.click(within(dialog).getByRole("button", { name: /Mind B/i }));

    await waitFor(() => {
      expect(switchMind).toHaveBeenCalledWith("mind-b");
    });
    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Mind B");
    expect(screen.queryByText(/From Mind A/i)).not.toBeInTheDocument();
  });

  it("creates a new Mind from scratch via the Mind selector and switches to a clean workspace", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-03T11:00:00Z",
      }),
    };
    const mindA = { mindId: "mind-a", name: "Mind A", rootDir: "/tmp/MindA", active: true };
    const mindC = { mindId: "mind-c", name: "Mind C", rootDir: "/tmp/MindC", active: true };
    const createMind = vi.fn().mockResolvedValue({
      activeMind: mindC,
      minds: [{ ...mindA, active: false }, mindC],
      files: [],
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: mindA,
        minds: [mindA],
        files: [{ path: "a-note.md", name: "a-note.md", isDir: false }],
      }),
      createMind,
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "a-note.md",
        title: "a-note",
        content: "# From Mind A\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-a",
                uri: "a-note.md",
                title: "a-note",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/From Mind A/i)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("status-mind-name"));
    const dialog = await screen.findByRole("dialog", { name: /^Minds$/i });
    const input = within(dialog).getByLabelText(/Mind Name/i);
    fireEvent.change(input, { target: { value: "Mind C" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^Create Mind$/i }));

    await waitFor(() => {
      expect(createMind).toHaveBeenCalledWith("Mind C");
    });
    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Mind C");
    expect(screen.queryByText(/From Mind A/i)).not.toBeInTheDocument();
  });

  it("does not loop readNote or re-open the error dialog when a restored tab file is not found", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-03T12:00:00Z",
      }),
    };
    const readNote = vi.fn().mockRejectedValue(new Error("file not found"));
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-missing",
                uri: "deleted-file.md",
                title: "deleted-file",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/file not found/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^OK$/i }));

    await waitFor(() => {
      expect(screen.queryByText(/file not found/i)).not.toBeInTheDocument();
    });
    expect(readNote).toHaveBeenCalledTimes(1);
  });

  it("renames and deletes Minds from the Minds dialog with confirmation", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-03T12:25:00Z",
      }),
    };
    const mindA = { mindId: "mind-a", name: "Mind A", rootDir: "/tmp/MindA", active: true };
    const mindB = { mindId: "mind-b", name: "Mind B", rootDir: "/tmp/MindB", active: false };
    const renameMind = vi.fn().mockResolvedValue({
      activeMind: { ...mindA, name: "Mind A Renamed" },
      minds: [{ ...mindA, name: "Mind A Renamed" }, mindB],
      files: [{ path: "a-note.md", name: "a-note.md", isDir: false }],
    });
    const deleteMind = vi.fn().mockResolvedValue({
      activeMind: { ...mindB, active: true },
      minds: [{ ...mindB, active: true }],
      files: [{ path: "b-note.md", name: "b-note.md", isDir: false }],
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: mindA,
        minds: [mindA, mindB],
        files: [{ path: "a-note.md", name: "a-note.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      renameMind,
      deleteMind,
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "a-note.md",
        title: "a-note",
        content: "# From Mind A\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-a",
                uri: "a-note.md",
                title: "a-note",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/From Mind A/i)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("status-mind-name"));
    const dialog = await screen.findByRole("dialog", { name: /^Minds$/i });

    // Rename Mind A
    fireEvent.click(within(dialog).getByRole("button", { name: /^Rename Mind A$/i }));
    const renameInput = within(dialog).getByLabelText(/Rename Mind A to/i);
    fireEvent.change(renameInput, { target: { value: "Mind A Renamed" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^Save$/i }));

    await waitFor(() => {
      expect(renameMind).toHaveBeenCalledWith("mind-a", "Mind A Renamed");
    });
    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Mind A Renamed");

    // Delete Mind A Renamed (requires confirmation)
    fireEvent.click(within(dialog).getByRole("button", { name: /^Delete Mind A Renamed$/i }));
    fireEvent.click(within(dialog).getByRole("button", { name: /^Confirm Delete$/i }));

    await waitFor(() => {
      expect(deleteMind).toHaveBeenCalledWith("mind-a");
    });
    expect(screen.getByTestId("status-mind-name")).toHaveTextContent("Mind B");
    expect(screen.queryByText(/From Mind A/i)).not.toBeInTheDocument();
  });

  it("refreshes calendar files and open daily note from filesystem when window regains focus", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-03T13:00:00Z",
      }),
    };
    const listFiles = vi
      .fn()
      .mockResolvedValueOnce([])
      .mockResolvedValue([
        {
          path: "events/2026-12-03T11-00.md",
          name: "2026-12-03T11-00.md",
          title: "External Event",
          isDir: false,
        },
      ]);
    const getDailyNote = vi
      .fn()
      .mockResolvedValueOnce({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] })
      .mockResolvedValue({
        uri: "daily://2026-12-03",
        date: "2026-12-03",
        cards: [
          {
            eventId: "2026-12-03T11-00",
            eventPath: "events/2026-12-03T11-00.md",
            title: "External Event",
            occurredAt: "2026-12-03T11:00:00Z",
            body: "Synced from disk",
          },
        ],
      });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles,
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote,
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-daily",
                uri: "daily://2026-12-03",
                title: "2026-12-03",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    await screen.findByTestId("status-mind-name");
    expect(await screen.findByText(/No events recorded for 2026-12-03/i)).toBeInTheDocument();

    act(() => {
      window.dispatchEvent(new Event("focus"));
    });

    expect(await screen.findByText(/Synced from disk/i)).toBeInTheDocument();
    expect(listFiles).toHaveBeenCalled();
  });

  it("installs and activates a local semantic search model from Settings", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-03T17:30:00Z",
      }),
    };
    const initialStatus = {
      activeModelId: "",
      modelsDir: "/tmp/braindump/models",
      models: [
        {
          id: "all-MiniLM-L6-v2",
          name: "all-MiniLM-L6-v2",
          description: "Fast on CPU (~90 MB, 6 layers, 384 dims)",
          dimensions: 384,
          sizeMb: 90,
          installed: false,
          active: false,
        },
        {
          id: "bge-small-en-v1.5",
          name: "bge-small-en-v1.5",
          description: "Higher retrieval accuracy (~133 MB, 12 layers, 384 dims)",
          dimensions: 384,
          sizeMb: 133,
          installed: false,
          active: false,
        },
      ],
    };
    const installedStatus = {
      activeModelId: "all-MiniLM-L6-v2",
      modelsDir: "/tmp/braindump/models",
      models: [
        { ...initialStatus.models[0], installed: true, active: true },
        initialStatus.models[1],
      ],
    };
    const getSemanticSearchStatus = vi.fn().mockResolvedValue(initialStatus);
    const installSemanticModel = vi.fn().mockResolvedValue(installedStatus);
    const selectSemanticModel = vi.fn().mockResolvedValue(initialStatus);

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-03", date: "2026-12-03", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getSemanticSearchStatus,
      installSemanticModel,
      selectSemanticModel,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);
    await screen.findByTestId("status-mind-name");

    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    const dialog = await screen.findByRole("dialog", { name: /Preferences/i });
    fireEvent.click(within(dialog).getByRole("tab", { name: /^AI$/i }));

    expect(await within(dialog).findByText(/all-MiniLM-L6-v2/i)).toBeInTheDocument();
    expect(within(dialog).getByText(/bge-small-en-v1\.5/i)).toBeInTheDocument();

    const installButtons = within(dialog).getAllByRole("button", { name: /Install & Activate/i });
    fireEvent.click(installButtons[0]);

    await waitFor(() => {
      expect(installSemanticModel).toHaveBeenCalledWith("all-MiniLM-L6-v2");
    });
    expect(await within(dialog).findByText(/Active Model: all-MiniLM-L6-v2/i)).toBeInTheDocument();
  });

  it("shows a loading indicator while a note is being loaded", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-04T16:40:00Z",
      }),
    };
    let resolveNote!: (doc: { relPath: string; title: string; content: string; isEvent: boolean }) => void;
    const readNote = vi.fn().mockImplementation(
      () =>
        new Promise<{ relPath: string; title: string; content: string; isEvent: boolean }>((res) => {
          resolveNote = res;
        }),
    );
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ path: "Paul.md", name: "Paul.md", title: "Paul" }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Paul.md", name: "Paul.md", title: "Paul" }]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-04", date: "2026-12-04", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);
    await screen.findByRole("button", { name: /^Explorer$/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByRole("button", { name: /Paul\.md/i }));

    expect(await screen.findByTestId("note-loading-indicator")).toHaveTextContent(/Loading Paul/i);

    resolveNote({
      relPath: "Paul.md",
      title: "Paul",
      content: "# Paul\n\nLoaded note body.\n",
      isEvent: false,
    });
    expect(await screen.findByText(/Loaded note body\./i)).toBeInTheDocument();
  });

  it("logs contextual errors instead of swallowing rejections from startup status queries", async () => {
    const consoleSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-04T16:40:00Z",
      }),
      getUpdateStatus: vi.fn().mockRejectedValue(new Error("update check failed")),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-04", date: "2026-12-04", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getSemanticSearchStatus: vi.fn().mockRejectedValue(new Error("semantic unavailable")),
      getRecordingStatus: vi.fn().mockRejectedValue(new Error("recorder unavailable")),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await waitFor(() => {
      expect(consoleSpy).toHaveBeenCalledWith(
        expect.stringContaining("semantic search status"),
        expect.any(Error),
      );
      expect(consoleSpy).toHaveBeenCalledWith(
        expect.stringContaining("recording status"),
        expect.any(Error),
      );
      expect(consoleSpy).toHaveBeenCalledWith(
        expect.stringContaining("update status"),
        expect.any(Error),
      );
    });
    consoleSpy.mockRestore();
  });

  it("wires saveWorkspaceSession through WorkspaceGateway instead of no-op stubs", async () => {
    const saveWorkspaceSession = vi.fn().mockResolvedValue(undefined);
    const undockPaneToNewWindow = vi.fn().mockResolvedValue({ windowId: "undock-1" });
    const redockWindowToMain = vi.fn().mockResolvedValue(undefined);

    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0-test",
        ready: true,
        checkedAt: "2026-12-07T00:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-04", date: "2026-12-04", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      saveWorkspaceSession,
      undockPaneToNewWindow,
      redockWindowToMain,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await waitFor(
      () => {
        expect(saveWorkspaceSession).toHaveBeenCalledWith(
          expect.objectContaining({
            windowId: "main",
            mindPath: "/tmp/Personal",
          }),
        );
      },
      { timeout: 2000 },
    );
  });

  it("restores saved open tabs and tool panel state on startup via loadWorkspaceSession", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-07T14:00:00Z",
      }),
    };
    const loadWorkspaceSession = vi.fn().mockResolvedValue({
      windowId: "main",
      panes: [
        {
          paneId: "pane-1",
          tabs: [
            {
              tabId: "tab-saved-1",
              uri: "Notes/Reopened.md",
              title: "Reopened",
              pinned: false,
              isActive: true,
              cursor: { line: 1, column: 1 },
              scrollTop: 0,
              foldedRanges: [],
              viewer: {},
            },
          ],
        },
      ],
      toolPanel: { expanded: true, activeTool: "search", drawerWidth: 280 },
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ name: "Reopened.md", path: "Notes/Reopened.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ name: "Reopened.md", path: "Notes/Reopened.md", isDir: false }]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Notes/Reopened.md",
        title: "Reopened",
        content: "# Reopened\n\nRestored content.\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-07", date: "2026-12-07", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      loadWorkspaceSession,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    expect(await screen.findByText(/Restored content\./i)).toBeInTheDocument();
    expect(loadWorkspaceSession).toHaveBeenCalledWith("/tmp/Personal", "main");
  });

  it("wires Backlinks and History drawers to backend data and restores snapshots", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-08T07:45:00Z",
      }),
    };
    const restoreFileHistory = vi.fn().mockResolvedValue("# Target\n\nRestored Version 1.\n");
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: {
          mindId: "mind-1",
          name: "Personal",
          rootDir: "/tmp/Personal",
          active: true,
        },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [
          { name: "Target.md", path: "Notes/Target.md", isDir: false },
          { name: "Source.md", path: "Notes/Source.md", isDir: false },
        ],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { name: "Target.md", path: "Notes/Target.md", isDir: false },
        { name: "Source.md", path: "Notes/Source.md", isDir: false },
      ]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Notes/Target.md",
        title: "Target",
        content: "# Target\n\nCurrent Version 2.\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-07", date: "2026-12-07", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getBacklinks: vi.fn().mockResolvedValue([
        {
          sourcePath: "Notes/Source.md",
          sourceTitle: "Source",
          lineNumber: 3,
          snippet: "See [[Notes/Target]].",
        },
      ]),
      listFileHistory: vi.fn().mockResolvedValue([
        {
          snapshotId: "snap-1",
          createdAt: "2026-12-08T10:00:00Z",
          sha256: "abc123def456",
          summary: "25 bytes",
        },
      ]),
      restoreFileHistory,
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "tab-target",
                uri: "Notes/Target.md",
                title: "Target",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/Current Version 2\./i)).toBeInTheDocument();

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Notes/Target.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Toggle Backlinks Drawer/i }));
    expect(await screen.findByText(/See \[\[Notes\/Target\]\]\./i)).toBeInTheDocument();

    fireEvent.contextMenu(screen.getByTestId("workspace-tab-Notes/Target.md"));
    fireEvent.click(screen.getByRole("menuitem", { name: /Toggle History Drawer/i }));
    const restoreBtn = await screen.findByRole("button", { name: /Restore/i });
    fireEvent.click(restoreBtn);

    await waitFor(() => {
      expect(restoreFileHistory).toHaveBeenCalledWith("Notes/Target.md", "snap-1");
    });
    expect(await screen.findByText(/Restored Version 1\./i)).toBeInTheDocument();
  });

  it("live-syncs open note buffers and file tree on workspace.note.saved and workspace.files.changed", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-08T07:46:00Z",
      }),
    };
    let noteSavedListener: ((ev: { mindId?: string; relPath: string; content: string }) => void) | null = null;
    let filesChangedListener: ((ev: { mindId?: string }) => void) | null = null;
    const listFiles = vi
      .fn()
      .mockResolvedValueOnce([{ name: "Shared.md", path: "Notes/Shared.md", isDir: false }])
      .mockResolvedValue([
        { name: "Shared.md", path: "Notes/Shared.md", isDir: false },
        { name: "NewFromOtherWindow.md", path: "Notes/NewFromOtherWindow.md", isDir: false },
      ]);

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [{ name: "Shared.md", path: "Notes/Shared.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles,
      readNote: vi.fn().mockResolvedValue({
        relPath: "Notes/Shared.md",
        title: "Shared",
        content: "# Shared\n\nInitial text.\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-08", date: "2026-12-08", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      subscribeNoteSaved: (cb) => {
        noteSavedListener = cb;
        return () => {
          noteSavedListener = null;
        };
      },
      subscribeFilesChanged: (cb) => {
        filesChangedListener = cb;
        return () => {
          filesChangedListener = null;
        };
      },
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-main",
            tabs: [
              {
                tabId: "tab-shared",
                uri: "Notes/Shared.md",
                title: "Shared",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/Initial text\./i)).toBeInTheDocument();

    act(() => {
      noteSavedListener?.({
        mindId: "mind-1",
        relPath: "Notes/Shared.md",
        content: "# Shared\n\nUpdated from detached window.\n",
      });
      filesChangedListener?.({ mindId: "mind-1" });
    });

    expect(await screen.findByText(/Updated from detached window\./i)).toBeInTheDocument();
    await waitFor(() => {
      expect(listFiles).toHaveBeenCalledTimes(2);
    });
  });

  it("opens Trash modal from the rail and restores a deleted note", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-08T08:19:00Z",
      }),
    };
    const restoreFromTrash = vi.fn().mockResolvedValue("Notes/Deleted.md");
    const listTrash = vi
      .fn()
      .mockResolvedValueOnce([
        {
          id: "trash_00000001_abc",
          originalPath: "Notes/Deleted.md",
          kind: "note",
          sizeBytes: 42,
          deletedAt: "2026-12-08T08:00:00Z",
          purgeAfter: "2026-12-15T08:00:00Z",
        },
      ])
      .mockResolvedValue([]);
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "Notes/Deleted.md",
        title: "Deleted",
        content: "# Deleted\n\nRestored!\n",
        isEvent: false,
      }),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-08", date: "2026-12-08", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTrash,
      restoreFromTrash,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    expect((await screen.findAllByText(/Personal/i)).length).toBeGreaterThan(0);
    const trashBtn = await screen.findByRole("button", { name: /^Trash$/i });
    fireEvent.click(trashBtn);

    expect(await screen.findByText("Notes/Deleted.md")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^Restore$/i }));

    await waitFor(() => {
      expect(restoreFromTrash).toHaveBeenCalledWith("trash_00000001_abc");
    });
    expect(await screen.findByText(/Trash is empty\./i)).toBeInTheDocument();
  });

  it("deletes a newly created unmodified event if closed immediately, but keeps it if edited", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.2.0-dev",
        ready: true,
        checkedAt: "2026-12-08T08:30:00Z",
      }),
    };
    const deleteFile = vi.fn().mockResolvedValue(undefined);
    const quickCapture = vi
      .fn()
      .mockResolvedValueOnce({
        id: "evt-1",
        relPath: "events/2026-12-08T08-30-00.md",
        title: "New Event",
        occurredAt: "2026-12-08T08:30:00Z",
        body: "",
        rawMarkdown: "---\ntitle: New Event\n---\n\n",
      })
      .mockResolvedValueOnce({
        id: "evt-2",
        relPath: "events/2026-12-08T08-31-00.md",
        title: "New Event",
        occurredAt: "2026-12-08T08:31:00Z",
        body: "",
        rawMarkdown: "---\ntitle: New Event\n---\n\n",
      });

    const readNote = vi.fn().mockImplementation(async (relPath: string) => ({
      relPath,
      title: "New Event",
      content: "---\ntitle: New Event\n---\n\n",
      isEvent: true,
    }));

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true },
        minds: [{ mindId: "mind-1", name: "Personal", rootDir: "/tmp/Personal", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote,
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture,
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-08", date: "2026-12-08", cards: [] }),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      deleteFile,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);
    expect((await screen.findAllByText(/Personal/i)).length).toBeGreaterThan(0);

    // 1. Accidental Ctrl+Shift+N then immediate Ctrl+W deletes the unmodified event
    fireEvent.keyDown(window, { key: "N", ctrlKey: true, shiftKey: true });
    const tab1 = await screen.findByTestId("workspace-tab-events/2026-12-08T08-30-00.md");
    expect(tab1).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "w", ctrlKey: true });

    await waitFor(() => {
      expect(deleteFile).toHaveBeenCalledWith("events/2026-12-08T08-30-00.md");
    });

    // 2. Ctrl+Shift+N, edit the note, then Ctrl+W keeps the event
    deleteFile.mockClear();
    fireEvent.keyDown(window, { key: "N", ctrlKey: true, shiftKey: true });
    expect(await screen.findByTestId("workspace-tab-events/2026-12-08T08-31-00.md")).toBeInTheDocument();

    const editor = await screen.findByRole("textbox");
    const cmView = EditorView.findFromDOM(editor);
    expect(cmView).not.toBeNull();
    act(() => {
      cmView!.dispatch({
        changes: { from: 0, to: cmView!.state.doc.length, insert: "---\ntitle: Standup\n---\n\nNotes here.\n" },
      });
    });
    fireEvent.keyDown(window, { key: "w", ctrlKey: true });

    await waitFor(() => {
      expect(screen.queryByTestId("workspace-tab-events/2026-12-08T08-31-00.md")).not.toBeInTheDocument();
    });
    expect(deleteFile).not.toHaveBeenCalled();
  });

  it("opens DocumentFindBar on window Ctrl+F in both note/event editors and DailyNoteView", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-08T09:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work" },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work" }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue(["inbox.md"]),
      readNote: vi.fn().mockResolvedValue({
        relPath: "inbox.md",
        title: "Inbox",
        content: "# Inbox\nHello world\n",
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      renameNote: vi.fn(),
      deleteFile: vi.fn(),
      quickCapture: vi.fn(),
      createEvent: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      rescheduleEvent: vi.fn(),
      resolveWikiLink: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({
        uri: "daily://2026-12-08",
        date: "2026-12-08",
        cards: [
          {
            eventId: "events/2026-12-08T09-00-00.md",
            eventPath: "events/2026-12-08T09-00-00.md",
            title: "Standup",
            occurredAt: "2026-12-08T09:00:00",
            body: "Hello daily",
          },
        ],
      }),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-inbox",
                uri: "inbox.md",
                title: "Inbox",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "tab-daily",
                uri: "daily://2026-12-08",
                title: "2026-12-08",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/Hello world/i)).toBeInTheDocument();

    // Pressing Ctrl+F on window (without focusing the editor first) opens Find in the note
    fireEvent.keyDown(window, { key: "f", ctrlKey: true });
    const noteFindInput = await screen.findByLabelText("Find in document");
    expect(noteFindInput).toBeInTheDocument();
    fireEvent.keyDown(noteFindInput, { key: "Escape" });

    // Switch to Daily Note tab and press Ctrl+F on window
    fireEvent.click(screen.getByRole("button", { name: "2026-12-08" }));
    expect(await screen.findByText(/Hello daily/i)).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "f", ctrlKey: true });
    expect(await screen.findByLabelText("Find in document")).toBeInTheDocument();
  });

  it("updates daily note event category icon when category is changed in event editor", async () => {
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-09T10:00:00Z",
      }),
    };
    const eventPath = "events/2026-12-08T09-00-00.md";
    let eventContent = "---\ntype: event\nid: evt-1\ncreated_at: 2026-12-08T09:00:00Z\n---\n# Call\n\nNotes";
    let savedCategory: string | undefined;

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [{ path: eventPath, name: "2026-12-08T09-00-00.md", title: "Call" }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([
        { path: eventPath, name: "2026-12-08T09-00-00.md", title: "Call" },
      ]),
      readNote: vi.fn().mockImplementation(async (relPath: string) => ({
        relPath,
        title: "Call",
        content: eventContent,
        isEvent: true,
      })),
      createNote: vi.fn(),
      saveNote: vi.fn().mockImplementation(async (_relPath: string, content: string) => {
        eventContent = content;
        const m = /category:\s*(\S+)/.exec(content);
        savedCategory = m?.[1];
      }),
      renameNote: vi.fn(),
      deleteFile: vi.fn(),
      quickCapture: vi.fn(),
      createEvent: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      rescheduleEvent: vi.fn(),
      resolveWikiLink: vi.fn(),
      getDailyNote: vi.fn().mockImplementation(async () => ({
        uri: "daily://2026-12-08",
        date: "2026-12-08",
        readOnly: true,
        cards: [
          {
            eventPath,
            eventId: "evt-1",
            title: "Call",
            category: savedCategory,
            occurredAt: "2026-12-08T09:00:00Z",
            timeLabel: "09:00",
            body: "Notes",
            rawMarkdown: eventContent,
          },
        ],
      })),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-left",
            tabs: [
              {
                tabId: "tab-daily",
                uri: "daily://2026-12-08",
                title: "2026-12-08",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
              {
                tabId: "tab-event",
                uri: eventPath,
                title: "Call",
                pinned: false,
                isActive: false,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByTestId("event-category-icon")).toHaveAttribute("aria-label", "Category: Other");

    // Switch to the event tab and change category to phone-call
    fireEvent.click(screen.getByRole("button", { name: "Call" }));
    const trigger = await screen.findByRole("button", { name: "Event category" });
    fireEvent.click(trigger);
    fireEvent.click(screen.getByRole("option", { name: "Phone Call" }));

    await waitFor(() => {
      expect(fakeWorkspace.saveNote).toHaveBeenCalledWith(
        eventPath,
        expect.stringContaining("category: phone-call"),
      );
    });

    // Switch back to the daily note tab and verify the category icon updated
    fireEvent.click(screen.getByRole("button", { name: "2026-12-08" }));
    await waitFor(() => {
      expect(screen.getByTestId("event-category-icon")).toHaveAttribute(
        "aria-label",
        "Category: Phone Call",
      );
    });
  });

  it("shows Minds Folder and Locate Folder on first-run / missing mindsDir", async () => {
    const selectDirectory = vi.fn().mockResolvedValue("/home/user/MovedBrainDump");
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-09T10:00:00Z",
      }),
      selectDirectory,
    };
    const locateMindsDir = vi.fn().mockResolvedValue({
      activeMind: { mindId: "m-1", name: "Work", rootDir: "/home/user/MovedBrainDump/Work", active: true },
      minds: [{ mindId: "m-1", name: "Work", rootDir: "/home/user/MovedBrainDump/Work", active: true }],
      files: [],
      mindsDir: "/home/user/MovedBrainDump",
      mindsDirMissing: false,
    });
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: null,
        minds: [],
        files: [],
        mindsDir: "/home/user/BrainDump",
        mindsDirMissing: true,
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      locateMindsDir,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    expect(await screen.findByLabelText("Minds Folder")).toHaveValue("/home/user/BrainDump");
    expect(screen.getByText(/Minds folder not found/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Locate Folder..." }));
    await waitFor(() => {
      expect(locateMindsDir).toHaveBeenCalledWith("/home/user/MovedBrainDump");
    });
  });

  it("shows Loading Mind screen instead of Work Mind while workspace state is loading", async () => {
    let resolveState!: (s: Awaited<ReturnType<WorkspaceGateway["getWorkspaceState"]>>) => void;
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        appName: "Brain Dump",
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-10T10:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockImplementation(
        () =>
          new Promise<Awaited<ReturnType<WorkspaceGateway["getWorkspaceState"]>>>((res) => {
            resolveState = res;
          }),
      ),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    expect(screen.getByText(/Loading Mind/i)).toBeInTheDocument();
    expect(screen.queryByText(/Work Mind/i)).not.toBeInTheDocument();

    resolveState({
      activeMind: { mindId: "m-1", name: "Personal", rootDir: "/home/user/BrainDump/Personal", active: true },
      minds: [{ mindId: "m-1", name: "Personal", rootDir: "/home/user/BrainDump/Personal", active: true }],
      files: [],
      mindsDir: "/home/user/BrainDump",
    });

    expect(await screen.findByTestId("status-mind-name")).toHaveTextContent("Personal");
    expect(screen.queryByText(/Loading Mind/i)).not.toBeInTheDocument();
  });

  it("loads UI preferences from backend AppSettings on mount and persists changes via saveUIPreferences", async () => {
    const getAppSettings = vi.fn().mockResolvedValue({
      preferences: {
        ...DEFAULT_PREFERENCES,
        themeMode: "light",
        showLineNumbers: true,
      },
      lastPdfExportDir: "/home/user/Docs",
    });
    const saveUIPreferences = vi.fn().mockResolvedValue({});
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T07:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getAppSettings,
      saveUIPreferences,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await waitFor(() => expect(getAppSettings).toHaveBeenCalled());
    await waitFor(() =>
      expect(document.documentElement.getAttribute("data-theme")).toBe("light"),
    );

    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    fireEvent.click(screen.getByRole("tab", { name: /^Appearance$/i }));
    const lineNumCheckbox = screen.getByLabelText("Show editor line numbers") as HTMLInputElement;
    expect(lineNumCheckbox.checked).toBe(true);

    fireEvent.click(lineNumCheckbox);
    expect(saveUIPreferences).toHaveBeenCalledWith(
      expect.objectContaining({ showLineNumbers: false, themeMode: "light" }),
    );
  });

  it("Reset to Defaults updates active Mind preferences and resets global themeMode to system", async () => {
    const getAppSettings = vi.fn().mockResolvedValue({
      themeMode: "light",
    });
    const getMindPreferences = vi.fn().mockResolvedValue({
      ...DEFAULT_PREFERENCES,
      linkColor: "#e06c75",
      showLineNumbers: true,
    });
    const saveThemeMode = vi.fn().mockResolvedValue({});
    const saveMindPreferences = vi.fn().mockImplementation(async (p) => p);
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T07:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [
          { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
          { mindId: "m-2", name: "Personal", rootDir: "/tmp/personal", active: false },
        ],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getAppSettings,
      getMindPreferences,
      saveThemeMode,
      saveMindPreferences,
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await waitFor(() =>
      expect(document.documentElement.getAttribute("data-theme")).toBe("light"),
    );
    await waitFor(() =>
      expect(document.documentElement.style.getPropertyValue("--bd-link-color")).toBe("#e06c75"),
    );

    fireEvent.click(screen.getByRole("button", { name: /^Settings$/i }));
    fireEvent.click(screen.getByRole("button", { name: /Reset to Defaults/i }));

    expect(saveMindPreferences).toHaveBeenCalledWith(
      expect.objectContaining({
        linkColor: DEFAULT_PREFERENCES.linkColor,
        showLineNumbers: false,
        themeMode: "system",
      }),
    );
    expect(saveThemeMode).toHaveBeenCalledWith("system");
  });

  it("displays silence countdown prompt with Keep Recording and handles recorder:auto_stopped", async () => {
    let onSilencePrompt: ((ev: { active: boolean; remainingSeconds?: number; silenceMinutes?: number }) => void) | null = null;
    let onAutoStopped: ((ev: { reason: string; message: string; result?: { assetPath: string; eventPath?: string; duration?: number } }) => void) | null = null;
    const keepRecording = vi.fn().mockResolvedValue(undefined);
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T07:00:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      keepRecording,
      subscribeRecorderSilencePrompt: (handler) => {
        onSilencePrompt = handler;
        return () => {
          onSilencePrompt = null;
        };
      },
      subscribeRecorderAutoStopped: (handler) => {
        onAutoStopped = handler;
        return () => {
          onAutoStopped = null;
        };
      },
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);

    await waitFor(() => expect(onSilencePrompt).not.toBeNull());

    onSilencePrompt!({ active: true, remainingSeconds: 45, silenceMinutes: 5 });
    expect(await screen.findByText(/No audio detected for 5 min/i)).toBeInTheDocument();
    expect(screen.getByText(/45s/i)).toBeInTheDocument();

    // Countdown ticks smoothly every 1 second without waiting for 5s backend watchdog ticks.
    await new Promise((r) => setTimeout(r, 1050));
    expect(await screen.findByText(/44s/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Keep Recording/i }));
    await waitFor(() => expect(keepRecording).toHaveBeenCalled());

    onAutoStopped!({
      reason: "low_disk_space",
      message: "Recording stopped automatically because available disk space is below 250 MB.",
      result: { assetPath: "assets/audio/2026-12-28T15-00-00.wav", duration: 12_000_000_000 },
    });
    expect(
      await screen.findByText(/Recording stopped automatically because available disk space is below 250 MB\./i),
    ).toBeInTheDocument();
  });

  it("closes all open tabs and avoids no-active-mind errors when deleting the active Mind", async () => {
    globalThis.localStorage?.setItem("braindump.workspaceLayout.main./tmp/mind-a", '{"panes":[]}');
    globalThis.localStorage?.setItem("braindump.toolPanel.main./tmp/mind-a", '{"expanded":true}');

    const mindA = { mindId: "mind-a", name: "Mind A", rootDir: "/tmp/mind-a", active: true };
    let activeMind: typeof mindA | null = mindA;
    const deleteMind = vi.fn().mockImplementation(async () => {
      activeMind = null;
      return {
        activeMind: null,
        minds: [],
        files: [],
      };
    });
    const listTodos = vi.fn().mockImplementation(async () => {
      if (!activeMind) {
        throw new Error("no active mind");
      }
      return [];
    });
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T09:40:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: mindA,
        minds: [mindA],
        files: [{ path: "a-note.md", name: "a-note.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      deleteMind,
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn().mockImplementation(async (relPath: string) => {
        if (!activeMind) {
          throw new Error(`note not found: ${relPath}`);
        }
        return {
          relPath,
          title: "a-note",
          content: "# From Mind A\n",
          isEvent: false,
        };
      }),
      createNote: vi.fn(),
      saveNote: vi.fn().mockResolvedValue(undefined),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-14", date: "2026-12-14", cards: [] }),
      listTodos,
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-a",
                uri: "a-note.md",
                title: "a-note",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/From Mind A/i)).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("status-mind-name"));
    const dialog = await screen.findByRole("dialog", { name: /^Minds$/i });
    fireEvent.click(within(dialog).getByRole("button", { name: /^Delete Mind A$/i }));
    fireEvent.click(within(dialog).getByRole("button", { name: /^Confirm Delete$/i }));

    await waitFor(() => {
      expect(deleteMind).toHaveBeenCalledWith("mind-a");
    });

    await waitFor(() => {
      expect(screen.queryByText(/From Mind A/i)).not.toBeInTheDocument();
    });
    expect(screen.queryByText(/no active mind/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/note not found/i)).not.toBeInTheDocument();
    expect(globalThis.localStorage?.getItem("braindump.workspaceLayout.main./tmp/mind-a")).toBeNull();
    expect(globalThis.localStorage?.getItem("braindump.toolPanel.main./tmp/mind-a")).toBeNull();
  });

  it("shows a non-blocking popup when waiting on a background process via subscribeAppActivity", async () => {
    let emitActivity: ((ev: { active: boolean; message: string }) => void) | null = null;
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T12:35:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      subscribeAppActivity: vi.fn((handler) => {
        emitActivity = handler;
        return () => {
          emitActivity = null;
        };
      }),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);
    await waitFor(() => expect(emitActivity).not.toBeNull());

    emitActivity!({ active: true, message: "Waiting for Mind indexing before rescheduling event..." });
    expect(await screen.findByTestId("background-activity-popup")).toHaveTextContent(
      "Waiting for Mind indexing before rescheduling event...",
    );

    emitActivity!({ active: false, message: "" });
    await waitFor(() => {
      expect(screen.queryByTestId("background-activity-popup")).not.toBeInTheDocument();
    });
  });

  it("displays a dismissible warning banner when startup validity checks report issues", async () => {
    let emitWarnings: ((report: { issues: Array<{ code: string; title: string; message: string; path?: string }> }) => void) | null =
      null;
    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-20T16:25:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([]),
      readNote: vi.fn(),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getStartupWarnings: vi.fn().mockResolvedValue({ issues: [] }),
      subscribeStartupWarnings: vi.fn((handler) => {
        emitWarnings = handler;
        return () => {
          emitWarnings = null;
        };
      }),
    };

    render(<App gateway={fakeGateway} workspaceGateway={fakeWorkspace} />);
    await waitFor(() => expect(emitWarnings).not.toBeNull());

    emitWarnings!({
      issues: [
        {
          code: "corrupted_settings",
          title: "Corrupted settings.json",
          message: "Settings file could not be parsed.",
          path: "/tmp/Minds/.braindump/settings.json",
        },
      ],
    });

    const banner = await screen.findByTestId("startup-warnings-banner");
    expect(banner).toHaveTextContent("Corrupted settings.json");
    expect(banner).toHaveTextContent("Settings file could not be parsed.");
    expect(banner).toHaveTextContent("/tmp/Minds/.braindump/settings.json");

    fireEvent.click(within(banner).getByRole("button", { name: /dismiss/i }));
    await waitFor(() => {
      expect(screen.queryByTestId("startup-warnings-banner")).not.toBeInTheDocument();
    });
  });

  it("does not overwrite unsaved or in-flight-saving editor text when a sync pass completes", async () => {
    let resolveSave!: () => void;
    const saveNote = vi.fn().mockImplementation(
      () =>
        new Promise<void>((res) => {
          resolveSave = res;
        }),
    );
    const currentDiskContent = "# Note A\nRemote change from earlier\n";
    const readNote = vi.fn().mockImplementation(async (relPath: string) => ({
      relPath,
      title: "a",
      content: currentDiskContent,
      isEvent: false,
    }));
    const triggerSync = vi.fn().mockResolvedValue({
      status: { state: "synced", label: "Synced" },
      conflicts: [],
    });
    let syncHandler: ((ev: { state: string; label: string }) => void) | null = null;

    const fakeGateway: SystemGateway = {
      getHealthStatus: vi.fn().mockResolvedValue({
        version: "0.1.0-dev",
        ready: true,
        checkedAt: "2026-12-14T12:45:00Z",
      }),
    };
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true },
        minds: [{ mindId: "m-1", name: "Work", rootDir: "/tmp/work", active: true }],
        files: [{ path: "notes/a.md", name: "a.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "notes/a.md", name: "a.md", isDir: false }]),
      readNote,
      createNote: vi.fn(),
      saveNote,
      quickCapture: vi.fn(),
      getDailyNote: vi.fn(),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
      searchNotes: vi.fn().mockResolvedValue([]),
      getSyncSettings: vi.fn().mockResolvedValue({
        provider: "s3",
        bucketOrRepo: "b",
        regionOrBranch: "us-west-2",
        prefix: "Work",
        e2eeEnabled: false,
        hasSavedPassphrase: false,
      }),
      triggerSync,
      subscribeSyncStatus: vi.fn((h) => {
        syncHandler = h;
        return () => {
          syncHandler = null;
        };
      }),
    };

    render(
      <App
        gateway={fakeGateway}
        workspaceGateway={fakeWorkspace}
        initialPanes={[
          {
            paneId: "pane-1",
            tabs: [
              {
                tabId: "tab-a",
                uri: "notes/a.md",
                title: "a",
                pinned: false,
                isActive: true,
                cursor: { line: 1, column: 1 },
                scrollTop: 0,
                foldedRanges: [],
                viewer: {},
              },
            ],
          },
        ]}
      />,
    );

    expect(await screen.findByText(/Remote change from earlier/i)).toBeInTheDocument();

    // User types new text, then the 500ms save timer fires and saveNote is in-flight.
    const cmContent = document.querySelector(".cm-content") as HTMLElement;
    expect(cmContent).toBeTruthy();
    fireEvent.input(cmContent, { target: { textContent: "# Note A\nMy brand new unsaved text\n" } });

    // Wait for saveNote to be called (timer fired -> pendingSavesRef was cleared while saveNote is in-flight).
    await waitFor(() => expect(saveNote).toHaveBeenCalled(), { timeout: 2000 });

    // Trigger Sync Now while saveNote is still in-flight!
    const callsBeforeSync = readNote.mock.calls.length;
    const syncBtn = await screen.findByRole("button", { name: /Synced/i });
    fireEvent.click(syncBtn);
    await waitFor(() => expect(triggerSync).toHaveBeenCalledTimes(2));

    // Even if readNote returns the older remote content, the editor MUST NOT lose "My brand new unsaved text"
    // and readNote should not be called again while saveNote is in flight.
    await new Promise((r) => setTimeout(r, 30));
    expect(readNote).toHaveBeenCalledTimes(callsBeforeSync);
    expect(document.body.textContent).toContain("My brand new unsaved text");
    resolveSave?.();
    void syncHandler;
  });

  it("opens unresolved WikiLinks as virtual notes without creating a disk file until edited", async () => {
    const createNote = vi.fn();
    const saveNote = vi.fn().mockResolvedValue(undefined);
    const readNote = vi.fn(async (relPath: string) => {
      if (relPath === "Source.md") {
        return {
          relPath: "Source.md",
          title: "Source",
          content: "# Source\n\nLink to [[Virtual Topic]] here.\n",
          isEvent: false,
        };
      }
      if (relPath === "Virtual Topic.md") {
        return {
          relPath: "Virtual Topic.md",
          title: "Virtual Topic",
          content: "# Virtual Topic\n",
          isEvent: false,
          isVirtual: true,
        };
      }
      throw new Error(`not found: ${relPath}`);
    });

    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Source.md", name: "Source.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Source.md", name: "Source.md", isDir: false }]),
      listVirtualNotes: vi.fn().mockResolvedValue(["Virtual Topic.md"]),
      readNote,
      createNote,
      saveNote,
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T09:50:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    fireEvent.click(screen.getByRole("button", { name: /^Explorer$/i }));
    fireEvent.click(await screen.findByText("Source.md"));
    const link = await screen.findByText("Virtual Topic");
    fireEvent.click(link);

    await waitFor(() => {
      expect(screen.getByTestId("workspace-tab-Virtual Topic.md")).toBeInTheDocument();
    });
    expect(createNote).not.toHaveBeenCalled();
    expect(saveNote).not.toHaveBeenCalled();
  });

  it("loads virtual notes on initial startup so WikiLink autocomplete suggests uncreated linked targets", async () => {
    const listVirtualNotes = vi.fn().mockResolvedValue(["John Smith.md"]);
    const fakeWorkspace: WorkspaceGateway = {
      getWorkspaceState: vi.fn().mockResolvedValue({
        activeMind: { mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true },
        minds: [{ mindId: "m1", name: "Work Mind", rootDir: "/tmp/mind", active: true }],
        files: [{ path: "Source.md", name: "Source.md", isDir: false }],
      }),
      createMind: vi.fn(),
      switchMind: vi.fn(),
      listFiles: vi.fn().mockResolvedValue([{ path: "Source.md", name: "Source.md", isDir: false }]),
      listVirtualNotes,
      readNote: vi.fn().mockResolvedValue({
        path: "Source.md",
        name: "Source.md",
        content: "# Source\n",
      }),
      createNote: vi.fn(),
      saveNote: vi.fn(),
      quickCapture: vi.fn(),
      getDailyNote: vi.fn().mockResolvedValue({ uri: "daily://2026-12-02", date: "2026-12-02", cards: [] }),
      searchNotes: vi.fn().mockResolvedValue([]),
      listTodos: vi.fn().mockResolvedValue([]),
      toggleTodo: vi.fn(),
    };

    render(
      <App
        gateway={{
          getHealthStatus: vi.fn().mockResolvedValue({
            appName: "Brain Dump",
            version: "0.1.0",
            ready: true,
            checkedAt: "2026-12-02T09:50:00Z",
          }),
        }}
        workspaceGateway={fakeWorkspace}
      />,
    );

    await screen.findByRole("button", { name: /New Event/i });
    await waitFor(() => {
      expect(listVirtualNotes).toHaveBeenCalled();
    });
  });
});
