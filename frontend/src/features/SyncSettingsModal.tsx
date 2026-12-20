import { useEffect, useState, type FormEvent, type KeyboardEvent } from "react";
import { ThemeIcon } from "../theme";

export type SyncProvider = "" | "s3" | "gcs" | "azure" | "git";

export interface SyncSettingsConfig {
  provider: SyncProvider;
  bucketOrRepo: string;
  regionOrBranch: string;
  prefix: string;
  e2eeEnabled: boolean;
  maskedAccessKey?: string;
  maskedSecretKey?: string;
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

export interface SyncVerifyResult {
  remoteFiles: number;
  localFiles: number;
  matched: number;
  missingLocally: string[];
  extraLocally: string[];
  shaMismatches: string[];
  passed: boolean;
}

export interface SyncSettingsPanelProps {
  initialConfig: SyncSettingsConfig;
  defaultMindName?: string;
  hasSavedPassphrase?: boolean;
  onSave: (config: SyncSettingsConfig, credentials: SyncCredentialsInput) => Promise<void>;
  onTestConnection?: (
    config: SyncSettingsConfig,
    credentials: SyncCredentialsInput,
  ) => Promise<SyncTestResult>;
  onVerifySync?: () => Promise<SyncVerifyResult>;
  onDetectS3Region?: (bucketName: string) => Promise<string>;
  onSaved?: () => void;
  onBusyChange?: (busy: boolean) => void;
}

export interface SyncSettingsModalProps extends SyncSettingsPanelProps {
  isOpen: boolean;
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
  setupGuideTitle: string;
}

const PROVIDER_META: Record<Exclude<SyncProvider, "">, ProviderFieldMeta> = {
  s3: {
    bucketOrRepoLabel: "Bucket Name",
    bucketOrRepoPlaceholder: "e.g. my-braindump-bucket",
    regionOrBranchLabel: "Region",
    regionOrBranchPlaceholder: "e.g. us-west-2",
    regionRequiredMessage: "Region is required.",
    accessKeyLabel: "Access Key ID",
    showSecretKey: true,
    setupGuideTitle: "AWS S3 Setup Guide & IAM Policy",
  },
  gcs: {
    bucketOrRepoLabel: "Bucket Name",
    bucketOrRepoPlaceholder: "e.g. my-gcs-bucket",
    regionOrBranchLabel: "Region",
    regionOrBranchPlaceholder: "e.g. us-central1",
    regionRequiredMessage: "Region is required.",
    accessKeyLabel: "Service Account JSON (optional if using ADC)",
    showSecretKey: false,
    setupGuideTitle: "GCP Cloud Storage Setup Guide",
  },
  azure: {
    bucketOrRepoLabel: "Container Name",
    bucketOrRepoPlaceholder: "e.g. braindump-sync",
    regionOrBranchLabel: "Storage Account",
    regionOrBranchPlaceholder: "e.g. mystorageaccount",
    regionRequiredMessage: "Storage account is required.",
    accessKeyLabel: "Account Key or SAS Token",
    showSecretKey: false,
    setupGuideTitle: "Azure Blob Setup Guide",
  },
  git: {
    bucketOrRepoLabel: "Repository",
    bucketOrRepoPlaceholder: "e.g. owner/repo",
    regionOrBranchLabel: "Branch",
    regionOrBranchPlaceholder: "e.g. main",
    regionRequiredMessage: "Branch is required.",
    accessKeyLabel: "Personal Access Token",
    showSecretKey: false,
    setupGuideTitle: "GitHub Setup Guide",
  },
};

function cleanPathSegments(raw: string): string[] {
  return raw
    .replace(/\\/g, "/")
    .split("/")
    .map((seg) => seg.trim())
    .filter((seg) => seg.length > 0);
}

function joinRemotePrefix(basePath: string, mindName: string): string {
  return [...cleanPathSegments(basePath), ...cleanPathSegments(mindName)].join("/");
}

function splitRemotePrefix(prefix: string, defaultMindName: string): { basePath: string; mindName: string } {
  const segs = cleanPathSegments(prefix);
  if (segs.length === 0) {
    return { basePath: "", mindName: defaultMindName.trim() };
  }
  if (segs.length === 1) {
    return { basePath: "", mindName: segs[0] };
  }
  return {
    basePath: segs.slice(0, -1).join("/"),
    mindName: segs[segs.length - 1],
  };
}

function buildS3IamPolicy(bucketOrRepo: string, basePath: string, mindName: string): string {
  const bucket = bucketOrRepo.trim().replace(/^s3:\/\//i, "").split("/")[0] || "<your-bucket>";
  const pathSegs = cleanPathSegments(basePath);
  const scopePrefix =
    pathSegs.length > 0
      ? pathSegs.join("/")
      : cleanPathSegments(mindName).join("/");
  const resourceArn = scopePrefix ? `arn:aws:s3:::${bucket}/${scopePrefix}/*` : `arn:aws:s3:::${bucket}/*`;
  const listStatement = scopePrefix
    ? {
        Sid: "ListBrainDumpPrefixOnly",
        Effect: "Allow",
        Action: "s3:ListBucket",
        Resource: `arn:aws:s3:::${bucket}`,
        Condition: { StringLike: { "s3:prefix": [`${scopePrefix}/*`] } },
      }
    : {
        Sid: "ListBucket",
        Effect: "Allow",
        Action: "s3:ListBucket",
        Resource: `arn:aws:s3:::${bucket}`,
      };

  return JSON.stringify(
    {
      Version: "2012-10-17",
      Statement: [
        listStatement,
        {
          Sid: "ReadWriteBrainDumpObjectsOnly",
          Effect: "Allow",
          Action: ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
          Resource: resourceArn,
        },
      ],
    },
    null,
    2,
  );
}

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

/** Inline panel for configuring Mind sync provider, credentials, and optional E2EE encryption. */
export function SyncSettingsPanel({
  initialConfig,
  defaultMindName = "",
  hasSavedPassphrase = false,
  onSave,
  onTestConnection,
  onVerifySync,
  onDetectS3Region,
  onSaved,
  onBusyChange,
}: SyncSettingsPanelProps) {
  const initialSplit = splitRemotePrefix(initialConfig.prefix, defaultMindName);
  const [provider, setProvider] = useState<SyncProvider>(initialConfig.provider);
  const [bucketOrRepo, setBucketOrRepo] = useState(initialConfig.bucketOrRepo);
  const [regionOrBranch, setRegionOrBranch] = useState(initialConfig.regionOrBranch);
  const [brainDumpPath, setBrainDumpPath] = useState(initialSplit.basePath);
  const [remoteMindName, setRemoteMindName] = useState(initialSplit.mindName);
  const [prefix, setPrefix] = useState(initialConfig.prefix);
  const [e2eeEnabled, setE2eeEnabled] = useState(initialConfig.e2eeEnabled);
  const [copiedPolicy, setCopiedPolicy] = useState(false);
  const [setupGuideOpen, setSetupGuideOpen] = useState(false);
  const [isDetectingRegion, setIsDetectingRegion] = useState(false);
  const [regionDetectError, setRegionDetectError] = useState<string | null>(null);

  const [accessKeyOrToken, setAccessKeyOrToken] = useState("");
  const [secretKey, setSecretKey] = useState("");
  const [e2eePassphrase, setE2eePassphrase] = useState("");

  const [isBusy, setIsBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [testSuccessMessage, setTestSuccessMessage] = useState<string | null>(null);

  useEffect(() => {
    onBusyChange?.(isBusy);
  }, [isBusy, onBusyChange]);

  useEffect(() => {
    const split = splitRemotePrefix(initialConfig.prefix, defaultMindName);
    setProvider(initialConfig.provider);
    setBucketOrRepo(initialConfig.bucketOrRepo);
    setRegionOrBranch(initialConfig.regionOrBranch);
    setBrainDumpPath(split.basePath);
    setRemoteMindName(split.mindName);
    setPrefix(initialConfig.prefix);
    setE2eeEnabled(initialConfig.e2eeEnabled);
    setCopiedPolicy(false);
    setSetupGuideOpen(false);
    setAccessKeyOrToken("");
    setSecretKey("");
    setE2eePassphrase("");
    setError(null);
    setTestSuccessMessage(null);
    setRegionDetectError(null);
    setIsBusy(false);
  }, [initialConfig, defaultMindName]);

  const isBlobProvider = provider === "s3" || provider === "gcs" || provider === "azure";
  const resolvedPrefix = isBlobProvider ? joinRemotePrefix(brainDumpPath, remoteMindName) : prefix.trim();

  const buildPayload = (): {
    config: SyncSettingsConfig;
    credentials: SyncCredentialsInput;
  } => ({
    config: {
      provider,
      bucketOrRepo: provider === "" ? "" : bucketOrRepo.trim(),
      regionOrBranch: provider === "" ? "" : regionOrBranch.trim(),
      prefix: provider === "" ? "" : resolvedPrefix,
      e2eeEnabled: provider === "" ? false : e2eeEnabled,
    },
    credentials: {
      accessKeyOrToken,
      secretKey,
      e2eePassphrase,
    },
  });

  const resolveS3RegionIfNeeded = async (): Promise<string> => {
    if (provider !== "s3" || !onDetectS3Region) {
      return regionOrBranch.trim();
    }
    const bucket = bucketOrRepo.trim();
    if (!bucket) {
      return "";
    }
    if (regionOrBranch.trim() !== "") {
      return regionOrBranch.trim();
    }
    setIsDetectingRegion(true);
    setRegionDetectError(null);
    try {
      const detected = (await onDetectS3Region(bucket)).trim();
      if (detected) {
        setRegionOrBranch(detected);
      }
      return detected;
    } catch (err) {
      console.warn(`[SyncSettingsModal] Failed to detect S3 region for bucket "${bucket}":`, err);
      const message = err instanceof Error && err.message ? err.message : "Could not detect region";
      setRegionDetectError(message);
      return "";
    } finally {
      setIsDetectingRegion(false);
    }
  };

  const runWithValidatedPayload = async (
    action: (config: SyncSettingsConfig, credentials: SyncCredentialsInput) => Promise<void>,
    fallbackError: string,
  ) => {
    if (isBusy) {
      return;
    }
    setIsBusy(true);
    setError(null);
    setTestSuccessMessage(null);
    try {
      const payload = buildPayload();
      if (payload.config.provider === "s3" && payload.config.regionOrBranch === "") {
        payload.config.regionOrBranch = await resolveS3RegionIfNeeded();
      }
      const validationError = validateSyncSettings(
        payload.config,
        payload.credentials.e2eePassphrase,
        hasSavedPassphrase,
      );
      if (validationError) {
        setError(validationError);
        return;
      }
      await action(payload.config, payload.credentials);
    } catch (err) {
      setError(err instanceof Error ? err.message : fallbackError);
    } finally {
      setIsBusy(false);
    }
  };

  const handleTestConnection = async () => {
    if (!onTestConnection) {
      return;
    }
    await runWithValidatedPayload(async (syncConfig, credentials) => {
      const result = await onTestConnection(syncConfig, credentials);
      if (result.ok) {
        setTestSuccessMessage(result.message);
      } else {
        setError(result.message);
      }
    }, "Connection test failed");
  };

  const handleVerifySync = async () => {
    if (!onVerifySync) {
      return;
    }
    setError(null);
    setTestSuccessMessage(null);
    setIsBusy(true);
    try {
      const res = await onVerifySync();
      if (res.passed) {
        setTestSuccessMessage(
          `Integrity verified: ${res.matched}/${res.remoteFiles} files verified (SHA-256 match).`,
        );
      } else {
        const samples = [
          ...res.missingLocally.slice(0, 3).map((p) => `missing: ${p}`),
          ...res.extraLocally.slice(0, 3).map((p) => `extra: ${p}`),
          ...res.shaMismatches.slice(0, 3).map((p) => `mismatch: ${p}`),
        ].join(", ");
        setError(
          `Sync mismatch (${res.matched} matched, ${res.missingLocally.length} missing locally, ${res.extraLocally.length} extra locally, ${res.shaMismatches.length} SHA-256 mismatch${res.shaMismatches.length === 1 ? "" : "es"})${samples ? `: ${samples}` : ""}`,
        );
      }
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : "Sync verification failed");
    } finally {
      setIsBusy(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    await runWithValidatedPayload(async (syncConfig, credentials) => {
      await onSave(syncConfig, credentials);
      onSaved?.();
    }, "Failed to save sync settings");
  };

  const handleBucketBlur = async () => {
    if (isBusy) {
      return;
    }
    await resolveS3RegionIfNeeded();
  };

  const meta = provider !== "" ? PROVIDER_META[provider] : null;

  return (
    <form onSubmit={handleSubmit} className="bd-todo-group" style={{ gap: "10px" }}>
          <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
            <label htmlFor="bd-sync-provider" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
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
                setRegionDetectError(null);
              }}
            >
              <option value="">Local Only</option>
              <option value="s3">AWS S3</option>
              <option value="gcs">GCP Cloud Storage</option>
              <option value="azure">Azure Blob</option>
              <option value="git">GitHub</option>
            </select>
            <div
              data-testid="sync-live-sync-warning"
              style={{
                fontSize: "11px",
                lineHeight: "1.4",
                color: "var(--bd-text-muted, #abb2bf)",
                marginTop: "2px",
              }}
            >
              Do not place your Minds folder inside third-party live-sync folders (OneDrive, Dropbox, iCloud, Google Drive) — use Brain Dump&apos;s built-in sync above to avoid database and settings conflicts.
            </div>
          </div>

          {meta ? (
            <>
              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-bucket" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                  {meta.bucketOrRepoLabel}
                </label>
                <input
                  id="bd-sync-bucket"
                  type="text"
                  className="bd-input"
                  placeholder={meta.bucketOrRepoPlaceholder}
                  value={bucketOrRepo}
                  onChange={(e) => {
                    setBucketOrRepo(e.target.value);
                    if (provider === "s3") {
                      setRegionOrBranch("");
                      setRegionDetectError(null);
                    }
                  }}
                  onBlur={() => void handleBucketBlur()}
                  disabled={isBusy}
                />
                {provider === "s3" ? (
                  <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #abb2bf)" }}>
                    {`Region: ${
                      isDetectingRegion
                        ? "Detecting…"
                        : regionOrBranch.trim() || "Auto-detected from bucket name"
                    }`}
                    {regionDetectError && !isDetectingRegion && !regionOrBranch.trim() ? (
                      <div
                        data-testid="s3-region-detect-error"
                        style={{ color: "var(--bd-danger-text, #e06c75)", marginTop: "2px" }}
                      >
                        {`Region auto-detection failed: ${regionDetectError}`}
                      </div>
                    ) : null}
                  </div>
                ) : null}
              </div>

              {provider !== "s3" ? (
                <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <label htmlFor="bd-sync-region" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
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
              ) : null}

              {isBlobProvider ? (
                <>
                  <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <label htmlFor="bd-sync-base-path" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                      Brain Dump Path (optional, multi-level allowed)
                    </label>
                    <input
                      id="bd-sync-base-path"
                      type="text"
                      className="bd-input"
                      placeholder="e.g. BrainFolder/SubFolder"
                      value={brainDumpPath}
                      onChange={(e) => setBrainDumpPath(e.target.value)}
                      disabled={isBusy}
                    />
                  </div>

                  <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                    <label htmlFor="bd-sync-mind-name" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                      Remote Mind Name (appended to path)
                    </label>
                    <input
                      id="bd-sync-mind-name"
                      type="text"
                      className="bd-input"
                      placeholder="e.g. MyMind"
                      value={remoteMindName}
                      onChange={(e) => setRemoteMindName(e.target.value)}
                      disabled={isBusy}
                    />
                  </div>

                  <div style={{ fontSize: "11px", color: "var(--bd-text-muted, #abb2bf)" }}>
                    Remote destination:{" "}
                    <code style={{ color: "var(--bd-text, #dcdfe4)" }}>
                      {`${provider === "s3" ? "s3" : provider === "gcs" ? "gs" : "azblob"}://${bucketOrRepo.trim() || "<bucket>"}/${resolvedPrefix ? `${resolvedPrefix}/` : ""}`}
                    </code>
                  </div>
                </>
              ) : (
                <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <label htmlFor="bd-sync-prefix" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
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
              )}

              <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                <label htmlFor="bd-sync-access-key" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                  {meta.accessKeyLabel}
                </label>
                <input
                  id="bd-sync-access-key"
                  type="password"
                  className="bd-input"
                  placeholder={
                    initialConfig.maskedAccessKey
                      ? `Saved: ${initialConfig.maskedAccessKey} (leave blank to keep)`
                      : "Stored securely in OS Keychain"
                  }
                  value={accessKeyOrToken}
                  onChange={(e) => setAccessKeyOrToken(e.target.value)}
                  disabled={isBusy}
                />
              </div>

              {meta.showSecretKey ? (
                <div style={{ display: "flex", flexDirection: "column", gap: "4px" }}>
                  <label htmlFor="bd-sync-secret-key" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                    Secret Access Key
                  </label>
                  <input
                    id="bd-sync-secret-key"
                    type="password"
                    className="bd-input"
                    placeholder={
                      initialConfig.maskedSecretKey
                        ? `Saved: ${initialConfig.maskedSecretKey} (leave blank to keep)`
                        : "Stored securely in OS Keychain"
                    }
                    value={secretKey}
                    onChange={(e) => setSecretKey(e.target.value)}
                    disabled={isBusy}
                  />
                </div>
              ) : null}

              <div style={{ display: "flex", justifyContent: "flex-start" }}>
                <button
                  type="button"
                  className="bd-btn"
                  onClick={() => setSetupGuideOpen(true)}
                  style={{
                    color: "var(--bd-link-color, #61afef)",
                    fontSize: "12px",
                  }}
                >
                  {meta.setupGuideTitle}
                </button>
              </div>

              {setupGuideOpen ? (
                <div
                  className="bd-modal-backdrop"
                  style={{ zIndex: 1100 }}
                  onClick={() => setSetupGuideOpen(false)}
                  onKeyDown={(e) => {
                    if (e.key === "Escape") {
                      e.preventDefault();
                      e.stopPropagation();
                      setSetupGuideOpen(false);
                    }
                  }}
                >
                  <div
                    role="dialog"
                    aria-modal="true"
                    aria-label="Sync Setup Guide"
                    className="bd-modal-dialog"
                    style={{ width: "min(560px, 92vw)", maxHeight: "82vh", overflowY: "auto" }}
                    onClick={(e) => e.stopPropagation()}
                  >
                    <div className="bd-daily-card-header">
                      <span style={{ fontWeight: 600, fontSize: "14px", color: "var(--bd-link-color, #61afef)" }}>
                        {meta.setupGuideTitle}
                      </span>
                      <button
                        type="button"
                        className="bd-btn"
                        aria-label="Close Setup Guide"
                        onClick={() => setSetupGuideOpen(false)}
                      >
                        <ThemeIcon name="close" size={14} />
                      </button>
                    </div>
                    {provider === "s3" ? (
                      <div style={{ display: "flex", flexDirection: "column", gap: "8px", fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                        <ol style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "4px" }}>
                          <li>In AWS Console → IAM → Policies → Create policy (JSON), paste the policy below.</li>
                          <li>In IAM → Users → Create user (e.g. <code>braindump-sync</code>) and attach that policy.</li>
                          <li>Open the user → Security credentials → Create access key (Application outside AWS).</li>
                          <li>Paste the Access Key ID and Secret Access Key in Settings, then click Test Connection.</li>
                        </ol>
                        <div style={{ display: "flex", justifyContent: "flex-end" }}>
                          <button
                            type="button"
                            className="bd-btn"
                            onClick={() => {
                              const policy = buildS3IamPolicy(bucketOrRepo, brainDumpPath, remoteMindName);
                              void navigator.clipboard?.writeText(policy).then(() => setCopiedPolicy(true));
                            }}
                          >
                            {copiedPolicy ? "Copied Policy" : "Copy IAM Policy"}
                          </button>
                        </div>
                        <pre
                          style={{
                            margin: 0,
                            padding: "8px",
                            borderRadius: "4px",
                            background: "var(--bd-bg, #181a1f)",
                            color: "var(--bd-text, #dcdfe4)",
                            fontSize: "11px",
                            overflowX: "auto",
                          }}
                        >
                          {buildS3IamPolicy(bucketOrRepo, brainDumpPath, remoteMindName)}
                        </pre>
                      </div>
                    ) : (
                      <div style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
                        {provider === "gcs" ? (
                          <ol style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "6px" }}>
                            <li>In Google Cloud Console → <strong>Cloud Storage → Buckets</strong>, create or choose a private bucket.</li>
                            <li>In <strong>IAM &amp; Admin → Service Accounts</strong>, create a service account (e.g. <code>braindump-sync</code>).</li>
                            <li>Open your bucket → <strong>Permissions</strong> → <strong>Grant access</strong>, add the service account, and assign the <strong>Storage Object User</strong> (<code>roles/storage.objectUser</code>) role. No JSON policy document is needed.</li>
                            <li>Open the service account → <strong>Keys → Add key → Create new key (JSON)</strong>, then paste the full JSON contents into <strong>Service Account JSON</strong> (or leave blank to use local Application Default Credentials).</li>
                            <li>Enter your Bucket Name and Region (e.g. <code>us-central1</code>), then click <strong>Test Connection</strong>.</li>
                          </ol>
                        ) : provider === "azure" ? (
                          <ol style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "6px" }}>
                            <li>In Azure Portal, open your <strong>Storage Account → Data storage → Containers</strong> and create a private container. No IAM policy JSON is needed.</li>
                            <li><strong>Option A (Recommended — Container SAS Token):</strong> Open the container → <strong>Shared access tokens</strong>, enable <strong>Read, Add, Create, Write, Delete, List</strong> permissions, set an expiration date, click <strong>Generate SAS token and URL</strong>, and copy the <strong>Blob SAS token</strong> (contains <code>sv=...</code>).</li>
                            <li><strong>Option B (Full Account Key):</strong> Open the Storage Account → <strong>Security + networking → Access keys</strong> and copy <code>key1</code>.</li>
                            <li>Enter the <strong>Container Name</strong>, <strong>Storage Account</strong> name, and paste the SAS token or Account Key, then click <strong>Test Connection</strong>.</li>
                          </ol>
                        ) : (
                          <ol style={{ margin: 0, paddingLeft: "18px", display: "flex", flexDirection: "column", gap: "4px" }}>
                            <li>Create a private GitHub repository (e.g. <code>owner/braindump-notes</code>).</li>
                            <li>In GitHub Settings → Developer settings → Fine-grained personal access tokens, create a token scoped to that repo with <strong>Contents: Read and write</strong>.</li>
                            <li>Paste the token in Settings and click Test Connection.</li>
                          </ol>
                        )}
                      </div>
                    )}
                  </div>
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
                    <label htmlFor="bd-sync-passphrase" style={{ fontSize: "12px", color: "var(--bd-text, #dcdfe4)" }}>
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
            <div style={{ display: "flex", gap: "8px", flexWrap: "wrap" }}>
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
              {onVerifySync && provider !== "" ? (
                <button
                  type="button"
                  className="bd-btn"
                  disabled={isBusy}
                  onClick={() => void handleVerifySync()}
                >
                  Verify Sync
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
  );
}

/** Modal for configuring Mind sync provider, credentials, and optional E2EE encryption. */
export function SyncSettingsModal({
  isOpen,
  onClose,
  ...panelProps
}: SyncSettingsModalProps) {
  const [isBusy, setIsBusy] = useState(false);

  if (!isOpen) {
    return null;
  }

  const handleClose = () => {
    if (!isBusy) {
      onClose();
    }
  };

  const handleDialogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.preventDefault();
      handleClose();
    }
  };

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

        <SyncSettingsPanel {...panelProps} onSaved={onClose} onBusyChange={setIsBusy} />
      </div>
    </div>
  );
}
