import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";

export type SyncProvider = "" | "s3" | "gcs" | "azure" | "git";

export interface SyncSettingsConfig {
  provider: SyncProvider;
  bucketOrRepo: string;
  regionOrBranch: string;
  prefix: string;
  e2eeEnabled: boolean;
}

export interface SyncCredentialsInput {
  accessKeyOrToken: string;
  secretKey: string;
  e2eePassphrase: string;
}

export interface SyncTestResult {
  ok: boolean;
  message: string;
}

export interface SyncSettingsModalProps {
  isOpen: boolean;
  initialConfig: SyncSettingsConfig;
  hasSavedPassphrase?: boolean;
  onSave: (config: SyncSettingsConfig, credentials: SyncCredentialsInput) => Promise<void>;
  onTestConnection?: (
    config: SyncSettingsConfig,
    credentials: SyncCredentialsInput,
  ) => Promise<SyncTestResult>;
  onClose: () => void;
}

interface ProviderFieldMeta {
  bucketOrRepoLabel: string;
  bucketOrRepoPlaceholder: string;
  regionOrBranchLabel: string;
  regionOrBranchPlaceholder: string;
  regionRequiredMessage: string;
  accessKeyLabel: string;
  showSecretKey: boolean;
}

const PROVIDER_META: Record<Exclude<SyncProvider, "">, ProviderFieldMeta> = {
  s3: {
    bucketOrRepoLabel: "Bucket Name",
    bucketOrRepoPlaceholder: "my-braindump-bucket",
    regionOrBranchLabel: "Region",
    regionOrBranchPlaceholder: "us-west-2",
    regionRequiredMessage: "Region is required.",
    accessKeyLabel: "Access Key ID",
    showSecretKey: true,
  },
  gcs: {
    bucketOrRepoLabel: "Bucket Name",
    bucketOrRepoPlaceholder: "my-gcs-bucket",
    regionOrBranchLabel: "Region",
    regionOrBranchPlaceholder: "us-central1",
    regionRequiredMessage: "Region is required.",
    accessKeyLabel: "Access Key ID",
    showSecretKey: true,
  },
  azure: {
    bucketOrRepoLabel: "Container Name",
    bucketOrRepoPlaceholder: "braindump-sync",
    regionOrBranchLabel: "Storage Account",
    regionOrBranchPlaceholder: "mystorageaccount",
    regionRequiredMessage: "Storage account is required.",
    accessKeyLabel: "Account Key / SAS Token",
    showSecretKey: true,
  },
  git: {
    bucketOrRepoLabel: "Repository",
    bucketOrRepoPlaceholder: "owner/repo",
    regionOrBranchLabel: "Branch",
    regionOrBranchPlaceholder: "main",
    regionRequiredMessage: "Branch is required.",
    accessKeyLabel: "Personal Access Token",
    showSecretKey: false,
  },
};

function validateSyncSettings(
  config: SyncSettingsConfig,
  e2eePassphrase: string,
  hasSavedPassphrase: boolean,
): string | null {
  if (config.provider === "") {
    return null;
  }
  if (!config.bucketOrRepo.trim()) {
    return "Bucket or repository is required.";
  }
  const meta = PROVIDER_META[config.provider];
  if (!config.regionOrBranch.trim()) {
    return meta.regionRequiredMessage;
  }
  if (config.e2eeEnabled && !hasSavedPassphrase && !e2eePassphrase.trim()) {
    return "E2EE passphrase is required when encryption is enabled.";
  }
  return null;
}

/** Modal for configuring Mind sync provider, credentials, and optional E2EE encryption. */
export function SyncSettingsModal({
  isOpen,
  initialConfig,
  hasSavedPassphrase = false,
  onSave,
  onTestConnection,
  onClose,
}: SyncSettingsModalProps) {
  const [provider, setProvider] = useState<SyncProvider>(initialConfig.provider);
  const [bucketOrRepo, setBucketOrRepo] = useState(initialConfig.bucketOrRepo);
  const [regionOrBranch, setRegionOrBranch] = useState(initialConfig.regionOrBranch);
  const [prefix, setPrefix] = useState(initialConfig.prefix);
  const [e2eeEnabled, setE2eeEnabled] = useState(initialConfig.e2eeEnabled);

  const [accessKeyOrToken, setAccessKeyOrToken] = useState("");
  const [secretKey, setSecretKey] = useState("");
  const [e2eePassphrase, setE2eePassphrase] = useState("");

  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [testSuccessMessage, setTestSuccessMessage] = useState<string | null>(null);

  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (isOpen && !wasOpenRef.current) {
      setProvider(initialConfig.provider);
      setBucketOrRepo(initialConfig.bucketOrRepo);
      setRegionOrBranch(initialConfig.regionOrBranch);
      setPrefix(initialConfig.prefix);
      setE2eeEnabled(initialConfig.e2eeEnabled);
      setAccessKeyOrToken("");
      setSecretKey("");
      setE2eePassphrase("");
      setError(null);
      setTestSuccessMessage(null);
      setIsBusy(false);
    }
    wasOpenRef.current = isOpen;
  }, [isOpen, initialConfig]);

  if (!isOpen) {
    return null;
  }

  const handleClose = () => {
    if (isBusy) {
      return;
    }
    onClose();
  };

  const handleDialogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      handleClose();
    }
  };

  const buildPayload = (): {
    config: SyncSettingsConfig;
    credentials: SyncCredentialsInput;
  } => ({
    config: {
      provider,
      bucketOrRepo: provider === "" ? "" : bucketOrRepo.trim(),
      regionOrBranch: provider === "" ? "" : regionOrBranch.trim(),
      prefix: provider === "" ? "" : prefix.trim(),
      e2eeEnabled: provider === "" ? false : e2eeEnabled,
    },
    credentials: {
      accessKeyOrToken,
      secretKey,
      e2eePassphrase,
    },
  });

  const handleTestConnection = async () => {
    if (!onTestConnection || isBusy) {
      return;
    }
    const { config, credentials } = buildPayload();
    const validationError = validateSyncSettings(config, credentials.e2eePassphrase, hasSavedPassphrase);
    if (validationError) {
      setError(validationError);
      setTestSuccessMessage(null);
      return;
    }

    setIsBusy(true);
    setError(null);
    setTestSuccessMessage(null);
    try {
      const result = await onTestConnection(config, credentials);
      if (result.ok) {
        setTestSuccessMessage(result.message);
      } else {
        setError(result.message);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Connection test failed");
    } finally {
      setIsBusy(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isBusy) {
      return;
    }
    const { config, credentials } = buildPayload();
    const validationError = validateSyncSettings(config, credentials.e2eePassphrase, hasSavedPassphrase);
    if (validationError) {
      setError(validationError);
      setTestSuccessMessage(null);
      return;
    }

    setIsBusy(true);
    setError(null);
    setTestSuccessMessage(null);
    try {
      await onSave(config, credentials);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save sync settings");
    } finally {
      setIsBusy(false);
    }
  };

  const meta = provider !== "" ? PROVIDER_META[provider] : null;

  return (
    <div className="bd-modal-backdrop" onKeyDown={handleDialogKeyDown}>
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Sync Settings"
        className="bd-modal-dialog"
      >
        <div className="bd-daily-card-header">
          <span
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: "8px",
              fontWeight: 600,
              fontSize: "14px",
              color: "var(--bd-link-color, #61afef)",
            }}
          >
            <ThemeIcon name="settings" size={15} />
            Sync Settings
          </span>
          <button
            type="button"
            className="bd-btn"
            aria-label="Close Sync Settings"
            onClick={handleClose}
            disabled={isBusy}
          >
            <ThemeIcon name="close" size={14} />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
          <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
            <label htmlFor="bd-sync-provider" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
              Sync Provider
            </label>
            <select
              id="bd-sync-provider"
              className="bd-select"
              value={provider}
              disabled={isBusy}
              onChange={(e) => {
                setProvider(e.target.value as SyncProvider);
                setError(null);
                setTestSuccessMessage(null);
              }}
            >
              <option value="">Local Only</option>
              <option value="s3">AWS S3</option>
              <option value="gcs">GCP Cloud Storage</option>
              <option value="azure">Azure Blob</option>
              <option value="git">GitHub</option>
            </select>
          </div>

          {meta ? (
            <>
              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-bucket" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                  {meta.bucketOrRepoLabel}
                </label>
                <input
                  id="bd-sync-bucket"
                  type="text"
                  className="bd-input"
                  placeholder={meta.bucketOrRepoPlaceholder}
                  value={bucketOrRepo}
                  onChange={(e) => setBucketOrRepo(e.target.value)}
                  disabled={isBusy}
                />
              </div>

              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-region" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                  {meta.regionOrBranchLabel}
                </label>
                <input
                  id="bd-sync-region"
                  type="text"
                  className="bd-input"
                  placeholder={meta.regionOrBranchPlaceholder}
                  value={regionOrBranch}
                  onChange={(e) => setRegionOrBranch(e.target.value)}
                  disabled={isBusy}
                />
              </div>

              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-prefix" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                  Key Prefix / Subfolder (optional)
                </label>
                <input
                  id="bd-sync-prefix"
                  type="text"
                  className="bd-input"
                  placeholder="braindump/"
                  value={prefix}
                  onChange={(e) => setPrefix(e.target.value)}
                  disabled={isBusy}
                />
              </div>

              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-access-key" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                  {meta.accessKeyLabel}
                </label>
                <input
                  id="bd-sync-access-key"
                  type="password"
                  className="bd-input"
                  placeholder="Stored securely in OS Keychain"
                  value={accessKeyOrToken}
                  onChange={(e) => setAccessKeyOrToken(e.target.value)}
                  disabled={isBusy}
                />
              </div>

              {meta.showSecretKey ? (
                <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <label htmlFor="bd-sync-secret-key" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                    Secret Access Key
                  </label>
                  <input
                    id="bd-sync-secret-key"
                    type="password"
                    className="bd-input"
                    placeholder="Stored securely in OS Keychain"
                    value={secretKey}
                    onChange={(e) => setSecretKey(e.target.value)}
                    disabled={isBusy}
                  />
                </div>
              ) : null}

              <div
                style={{
                  background: "var(--bd-bg-elevated, #181a1f)",
                  border: "1px solid var(--bd-border, #2c313a)",
                  borderRadius: "4px",
                  padding: "8px 10px",
                  display: "flex",
                  flexDirection: "column",
                  gap: "8px",
                }}
              >
                <label
                  htmlFor="bd-sync-e2ee"
                  style={{
                    display: "inline-flex",
                    alignItems: "center",
                    gap: "8px",
                    fontSize: "12px",
                    color: "var(--bd-text, #dcdfe4)",
                    cursor: "pointer",
                  }}
                >
                  <input
                    id="bd-sync-e2ee"
                    type="checkbox"
                    checked={e2eeEnabled}
                    disabled={isBusy}
                    onChange={(e) => setE2eeEnabled(e.target.checked)}
                  />
                  <ThemeIcon name="folderLocked" size={13} />
                  Enable End-to-End Encryption (E2EE)
                </label>

                {e2eeEnabled ? (
                  <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <label htmlFor="bd-sync-passphrase" style={{ fontSize: "12px", color: "var(--bd-text-muted, #abb2bf)" }}>
                      E2EE Passphrase
                    </label>
                    <input
                      id="bd-sync-passphrase"
                      type="password"
                      className="bd-input"
                      placeholder={
                        hasSavedPassphrase
                          ? "Leave blank to keep existing saved passphrase"
                          : "Enter encryption passphrase..."
                      }
                      value={e2eePassphrase}
                      onChange={(e) => setE2eePassphrase(e.target.value)}
                      disabled={isBusy}
                    />
                  </div>
                ) : null}
              </div>
            </>
          ) : null}

          {error ? (
            <div role="alert" className="bd-alert-error">
              {error}
            </div>
          ) : null}

          {testSuccessMessage ? (
            <div
              role="status"
              style={{
                background: "var(--bd-success-bg, #1f3a2d)",
                border: "1px solid var(--bd-success-border, #98c379)",
                color: "var(--bd-success-text, #c8e6b4)",
                borderRadius: "4px",
                padding: "6px 10px",
                fontSize: "12px",
                display: "flex",
                alignItems: "center",
                gap: "6px",
              }}
            >
              <ThemeIcon name="check" size={13} />
              {testSuccessMessage}
            </div>
          ) : null}

          <div className="bd-daily-card-header">
            <div>
              {onTestConnection && provider !== "" ? (
                <button
                  type="button"
                  className="bd-btn"
                  disabled={isBusy}
                  onClick={() => void handleTestConnection()}
                >
                  Test Connection
                </button>
              ) : null}
            </div>
            <button
              type="submit"
              className="bd-btn bd-btn-primary"
              disabled={isBusy}
            >
              {isBusy ? "Saving..." : "Save Sync Settings"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
