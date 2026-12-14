import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SyncSettingsModal, type SyncSettingsConfig } from "./SyncSettingsModal";

const DEFAULT_CONFIG: SyncSettingsConfig = {
  provider: "",
  bucketOrRepo: "",
  regionOrBranch: "",
  prefix: "",
  e2eeEnabled: false,
};

describe("SyncSettingsModal", () => {
  it("renders nothing when closed", () => {
    render(
      <SyncSettingsModal
        isOpen={false}
        initialConfig={DEFAULT_CONFIG}
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("supports Local Only mode without cloud fields and saves directly", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={DEFAULT_CONFIG}
        onSave={onSave}
        onClose={onClose}
      />,
    );

    expect(screen.getByRole("dialog", { name: /Sync Settings/i })).toBeInTheDocument();
    const providerSelect = screen.getByLabelText(/Sync Provider/i);
    expect(providerSelect).toHaveValue("");
    expect(screen.queryByLabelText(/Bucket Name/i)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));

    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(DEFAULT_CONFIG, {
        accessKeyOrToken: "",
        secretKey: "",
        e2eePassphrase: "",
      });
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("renders conditional provider fields for AWS S3, Azure Blob, and GitHub", () => {
    render(
      <SyncSettingsModal
        isOpen
        initialConfig={DEFAULT_CONFIG}
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const providerSelect = screen.getByLabelText(/Sync Provider/i);

    fireEvent.change(providerSelect, { target: { value: "s3" } });
    expect(screen.getByLabelText(/Bucket Name/i)).toBeInTheDocument();
    expect(screen.queryByLabelText(/Region/i)).not.toBeInTheDocument();
    expect(screen.getByText(/Region:/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Access Key ID/i)).toHaveAttribute("type", "password");
    expect(screen.getByLabelText(/Secret Access Key/i)).toHaveAttribute("type", "password");

    fireEvent.change(providerSelect, { target: { value: "gcs" } });
    expect(screen.getByLabelText(/Bucket Name/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Region/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Service Account JSON/i)).toHaveAttribute("type", "password");
    expect(screen.getByText(/GCP Cloud Storage Setup Guide/i)).toBeInTheDocument();

    fireEvent.change(providerSelect, { target: { value: "azure" } });
    expect(screen.getByLabelText(/Container Name/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Storage Account/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Account Key or SAS Token/i)).toHaveAttribute("type", "password");
    expect(screen.getByText(/Azure Blob Setup Guide/i)).toBeInTheDocument();

    fireEvent.change(providerSelect, { target: { value: "git" } });
    expect(screen.getByLabelText(/Repository/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Branch/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Personal Access Token/i)).toHaveAttribute("type", "password");
    expect(screen.queryByLabelText(/Secret Access Key/i)).not.toBeInTheDocument();
    expect(screen.getByText(/GitHub Setup Guide/i)).toBeInTheDocument();
  });

  it("validates required provider fields and E2EE passphrase fail-fast", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onTestConnection = vi.fn().mockResolvedValue({ ok: true, message: "Connected" });
    const onDetectS3Region = vi
      .fn()
      .mockRejectedValueOnce(new Error("not found"))
      .mockResolvedValueOnce("us-west-2");

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "",
          regionOrBranch: "",
          prefix: "",
          e2eeEnabled: false,
        }}
        onDetectS3Region={onDetectS3Region}
        onSave={onSave}
        onTestConnection={onTestConnection}
        onClose={vi.fn()}
      />,
    );

    // Missing bucket
    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Bucket or repository is required/i);
    expect(onSave).not.toHaveBeenCalled();

    // Fill bucket, region detection fails -> surfaces Region is required
    fireEvent.change(screen.getByLabelText(/Bucket Name/i), {
      target: { value: "my-braindump-bucket" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Test Connection/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Region is required/i);
    expect(onTestConnection).not.toHaveBeenCalled();

    // Blur bucket -> detects region, enable E2EE without passphrase
    fireEvent.blur(screen.getByLabelText(/Bucket Name/i));
    expect(await screen.findByText(/Region:\s*us-west-2/i)).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText(/Enable End-to-End Encryption/i));
    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/E2EE passphrase is required/i);
    expect(onSave).not.toHaveBeenCalled();

    // Provide passphrase -> saves successfully
    const passphraseInput = screen.getByLabelText(/E2EE Passphrase/i);
    expect(passphraseInput).toHaveAttribute("type", "password");
    fireEvent.change(passphraseInput, { target: { value: "correct-horse-battery-staple" } });
    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));

    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(
        {
          provider: "s3",
          bucketOrRepo: "my-braindump-bucket",
          regionOrBranch: "us-west-2",
          prefix: "",
          e2eeEnabled: true,
        },
        {
          accessKeyOrToken: "",
          secretKey: "",
          e2eePassphrase: "correct-horse-battery-staple",
        },
      );
    });
  });

  it("handles Test Connection success and failure results", async () => {
    const onTestConnection = vi
      .fn()
      .mockResolvedValueOnce({ ok: true, message: "Bucket reachable" })
      .mockResolvedValueOnce({ ok: false, message: "Access denied (403)" });

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "gcs",
          bucketOrRepo: "gcs-notes",
          regionOrBranch: "us-central1",
          prefix: "work/",
          e2eeEnabled: false,
        }}
        onSave={vi.fn()}
        onTestConnection={onTestConnection}
        onClose={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Test Connection/i }));
    expect(await screen.findByText(/Bucket reachable/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Test Connection/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Access denied \(403\)/i);
  });

  it("displays error alert when onSave rejects and guards Escape/close while busy", async () => {
    let rejectSave: ((reason?: unknown) => void) | undefined;
    const onSave = vi.fn(
      () =>
        new Promise<void>((_resolve, reject) => {
          rejectSave = reject;
        }),
    );
    const onClose = vi.fn();

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "git",
          bucketOrRepo: "darin/notes",
          regionOrBranch: "main",
          prefix: "",
          e2eeEnabled: false,
        }}
        onSave={onSave}
        onClose={onClose}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));

    const closeBtn = screen.getByRole("button", { name: /Close Sync Settings/i });
    expect(closeBtn).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(closeBtn);
    expect(onClose).not.toHaveBeenCalled();

    rejectSave?.(new Error("Keychain locked"));
    expect(await screen.findByRole("alert")).toHaveTextContent("Keychain locked");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("combines Brain Dump Path and Remote Mind Name into prefix and renders dynamic S3 IAM policy", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);

    render(
      <SyncSettingsModal
        isOpen
        defaultMindName="Personal"
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "other.darin",
          regionOrBranch: "us-west-2",
          prefix: "",
          e2eeEnabled: false,
        }}
        onSave={onSave}
        onClose={vi.fn()}
      />,
    );

    const mindInput = screen.getByLabelText(/Remote Mind Name/i);
    expect(mindInput).toHaveValue("Personal");

    fireEvent.change(screen.getByLabelText(/Brain Dump Path/i), {
      target: { value: "/team/BrainDump/" },
    });
    fireEvent.change(mindInput, { target: { value: "Work" } });

    expect(screen.getByText("s3://other.darin/team/BrainDump/Work/")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /AWS S3 Setup Guide & IAM Policy/i }));
    expect(screen.getByRole("dialog", { name: /Sync Setup Guide/i })).toBeInTheDocument();
    expect(screen.getByText(/arn:aws:s3:::other\.darin\/team\/BrainDump\/\*/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Close Setup Guide/i }));
    expect(screen.queryByRole("dialog", { name: /Sync Setup Guide/i })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));
    await waitFor(() => {
      expect(onSave).toHaveBeenCalledWith(
        {
          provider: "s3",
          bucketOrRepo: "other.darin",
          regionOrBranch: "us-west-2",
          prefix: "team/BrainDump/Work",
          e2eeEnabled: false,
        },
        {
          accessKeyOrToken: "",
          secretKey: "",
          e2eePassphrase: "",
        },
      );
    });
  });

  it("splits existing multi-level prefix into Brain Dump Path and Remote Mind Name on open", () => {
    render(
      <SyncSettingsModal
        isOpen
        defaultMindName="LocalName"
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "other.darin",
          regionOrBranch: "us-west-2",
          prefix: "org/BrainDump/RemoteName",
          e2eeEnabled: false,
        }}
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByLabelText(/Brain Dump Path/i)).toHaveValue("org/BrainDump");
    expect(screen.getByLabelText(/Remote Mind Name/i)).toHaveValue("RemoteName");
  });

  it("auto-detects S3 region on bucket blur and displays it read-only under Bucket Name", async () => {
    const onDetectS3Region = vi
      .fn()
      .mockResolvedValueOnce("us-west-2")
      .mockResolvedValueOnce("eu-west-1");

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "",
          regionOrBranch: "",
          prefix: "",
          e2eeEnabled: false,
        }}
        onDetectS3Region={onDetectS3Region}
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const bucketInput = screen.getByLabelText(/Bucket Name/i);
    fireEvent.change(bucketInput, { target: { value: "other.darin" } });
    fireEvent.blur(bucketInput);

    await waitFor(() => {
      expect(onDetectS3Region).toHaveBeenCalledWith("other.darin");
      expect(screen.getByText(/Region:\s*us-west-2/i)).toBeInTheDocument();
    });

    // Changing bucket name re-detects region for the new bucket.
    fireEvent.change(bucketInput, { target: { value: "another.bucket" } });
    fireEvent.blur(bucketInput);
    await waitFor(() => {
      expect(onDetectS3Region).toHaveBeenCalledWith("another.bucket");
      expect(screen.getByText(/Region:\s*eu-west-1/i)).toBeInTheDocument();
    });
  });

  it("displays masked saved access and secret key previews when editing existing settings", () => {
    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "other.darin",
          regionOrBranch: "us-west-2",
          prefix: "BrainDump/TestMind",
          e2eeEnabled: true,
          maskedAccessKey: "AKIA********MPLE",
          maskedSecretKey: "secr********4321",
        }}
        hasSavedPassphrase
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    expect(screen.getByPlaceholderText(/Saved:\s*AKIA\*{8}MPLE/i)).toBeInTheDocument();
    expect(screen.getByPlaceholderText(/Saved:\s*secr\*{8}4321/i)).toBeInTheDocument();
    expect(screen.queryByText(/Saved:\s*AKIA\*{8}MPLE/i)).not.toBeInTheDocument();
    expect(screen.getByLabelText(/Access Key ID/i)).toHaveValue("");
    expect(screen.getByLabelText(/Secret Access Key/i)).toHaveValue("");
  });

  it("logs console.warn and surfaces an inline hint when S3 region detection fails", async () => {
    const warnSpy = vi.spyOn(console, "warn").mockImplementation(() => {});
    try {
      const onDetectS3Region = vi.fn().mockRejectedValue(new Error("network timeout"));
      render(
        <SyncSettingsModal
          isOpen
          initialConfig={{
            provider: "s3",
            bucketOrRepo: "",
            regionOrBranch: "",
            prefix: "",
            e2eeEnabled: false,
          }}
          onDetectS3Region={onDetectS3Region}
          onSave={vi.fn()}
          onClose={vi.fn()}
        />,
      );

      const bucketInput = screen.getByLabelText(/Bucket Name/i);
      fireEvent.change(bucketInput, { target: { value: "unreachable-bucket" } });
      fireEvent.blur(bucketInput);

      expect(await screen.findByTestId("s3-region-detect-error")).toHaveTextContent(
        /network timeout/i,
      );
      expect(warnSpy).toHaveBeenCalledWith(
        expect.stringContaining("unreachable-bucket"),
        expect.any(Error),
      );
    } finally {
      warnSpy.mockRestore();
    }
  });

  it("runs Verify Sync and displays exact match and discrepancy summary", async () => {
    const onVerifySync = vi
      .fn()
      .mockResolvedValueOnce({
        remoteFiles: 42,
        localFiles: 42,
        matched: 42,
        missingLocally: [],
        extraLocally: [],
        shaMismatches: [],
        passed: true,
      })
      .mockResolvedValueOnce({
        remoteFiles: 42,
        localFiles: 42,
        matched: 40,
        missingLocally: ["notes/missing.md"],
        extraLocally: ["notes/extra.md"],
        shaMismatches: ["notes/changed.md"],
        passed: false,
      });

    render(
      <SyncSettingsModal
        isOpen
        initialConfig={{
          provider: "s3",
          bucketOrRepo: "my-bucket",
          regionOrBranch: "us-west-2",
          prefix: "Work",
          e2eeEnabled: true,
        }}
        hasSavedPassphrase
        onVerifySync={onVerifySync}
        onSave={vi.fn()}
        onClose={vi.fn()}
      />,
    );

    const verifyBtn = screen.getByRole("button", { name: /Verify Sync/i });
    fireEvent.click(verifyBtn);
    expect(await screen.findByRole("status")).toHaveTextContent(/42\/42 files verified/i);

    fireEvent.click(verifyBtn);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(/40 matched/i);
    expect(alert).toHaveTextContent(/1 missing locally/i);
    expect(alert).toHaveTextContent(/1 extra locally/i);
    expect(alert).toHaveTextContent(/1 SHA-256 mismatch/i);
  });
});
