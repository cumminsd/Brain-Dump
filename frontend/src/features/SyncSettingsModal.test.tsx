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
    expect(screen.getByLabelText(/Region/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Access Key ID/i)).toHaveAttribute("type", "password");
    expect(screen.getByLabelText(/Secret Access Key/i)).toHaveAttribute("type", "password");

    fireEvent.change(providerSelect, { target: { value: "azure" } });
    expect(screen.getByLabelText(/Container Name/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Storage Account/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Account Key \/ SAS Token/i)).toHaveAttribute("type", "password");

    fireEvent.change(providerSelect, { target: { value: "git" } });
    expect(screen.getByLabelText(/Repository/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Branch/i)).toBeInTheDocument();
    expect(screen.getByLabelText(/Personal Access Token/i)).toHaveAttribute("type", "password");
    expect(screen.queryByLabelText(/Secret Access Key/i)).not.toBeInTheDocument();
  });

  it("validates required provider fields and E2EE passphrase fail-fast", async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onTestConnection = vi.fn().mockResolvedValue({ ok: true, message: "Connected" });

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
        onSave={onSave}
        onTestConnection={onTestConnection}
        onClose={vi.fn()}
      />,
    );

    // Missing bucket
    fireEvent.click(screen.getByRole("button", { name: /Save Sync Settings/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Bucket or repository is required/i);
    expect(onSave).not.toHaveBeenCalled();

    // Fill bucket, missing region
    fireEvent.change(screen.getByLabelText(/Bucket Name/i), {
      target: { value: "my-braindump-bucket" },
    });
    fireEvent.click(screen.getByRole("button", { name: /Test Connection/i }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Region is required/i);
    expect(onTestConnection).not.toHaveBeenCalled();

    // Fill region, enable E2EE without passphrase
    fireEvent.change(screen.getByLabelText(/Region/i), {
      target: { value: "us-west-2" },
    });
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
});
