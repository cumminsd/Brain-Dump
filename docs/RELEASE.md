# Release Process

Brain Dump uses a single-source-of-truth [`VERSION`](../VERSION) file, build-time `-dev` suffix injection via [`Taskfile.yml`](../Taskfile.yml), and an atomic GitHub Actions release pipeline ([`.github/workflows/release.yml`](../.github/workflows/release.yml)).

## Architecture & Flow

```mermaid
flowchart LR
  Dev["Developer runs task release<br/>(clean, up-to-date main)"] --> Dispatch["gh workflow run release.yml --ref main"]
  Dispatch --> Validate["validate job:<br/>Check VERSION X.Y.Z &amp; tag vX.Y.Z unused"]
  Validate --> BuildLinux["build: linux/amd64<br/>RELEASE=true task build"]
  Validate --> BuildWin["build: windows/amd64<br/>RELEASE=true task build +<br/>Microsoft Trusted Signing"]
  Validate -.->|"Temporarily disabled in CI"| BuildMac["build: darwin/arm64<br/>RELEASE=true task package"]
  BuildLinux --> Publish["publish job:<br/>SHA256SUMS.txt, GitHub Release &amp; tag vX.Y.Z"]
  BuildWin --> Publish
  BuildMac -.->|"Optional when enabled"| Publish
  Publish --> Bump["Increment patch VERSION (X.Y.Z+1)<br/>Push [skip ci] commit to main"]
```

> **Note:** The `darwin/arm64` job in [`.github/workflows/release.yml`](../.github/workflows/release.yml) is currently commented out while testing Windows and Linux releases (`release-manifest` treats `darwin-arm64` as optional). Uncomment the `macos-latest` matrix entry in `release.yml` to re-enable macOS release builds.

## Azure Setup for Microsoft Trusted Signing (Start to Finish)

1. **Register the Resource Provider & Create the Signing Account**:
   - In the [Azure Portal](https://portal.azure.com), open **Subscriptions → [Your Subscription] → Settings → Resource providers**, search for `Microsoft.CodeSigning`, and click **Register** if it is not already registered.
   - Search for **Trusted Signing Accounts** (also shown as **Artifact Signing**) and click **+ Create**:
     - Choose your **Subscription** and **Resource group** (or create a new resource group).
     - Enter a unique **Account name** (this is your `AZURE_SIGNING_ACCOUNT_NAME`).
     - Choose a supported **Region** and **Pricing tier** (e.g., Basic), then click **Review + create → Create**.
   - Once deployed, open the Signing Account's **Overview** page and copy the **Account URI** (`AZURE_SIGNING_ENDPOINT`, e.g., `https://eus.codesigning.azure.net/`).
2. **Complete Identity Validation**:
   - In the Signing Account's left sidebar, go to **Objects → Identity validations → + New identity** (select **Public** for public Windows Authenticode/SmartScreen trust, or **Private** for internal-only signing).
   - Complete the verification steps and wait for the validation status to become **Succeeded**.
3. **Create a Certificate Profile**:
   - Go to **Objects → Certificate profiles → + Create**.
   - Enter a **Certificate profile name** (this is your `AZURE_SIGNING_CERT_PROFILE_NAME`).
   - Select **Profile type** (e.g., **Public Trust**), attach your validated identity from step 2, and click **Create**.
4. **Create a Microsoft Entra ID App Registration & Client Secret**:
   - Go to **Microsoft Entra ID → App registrations → + New registration** and create an app (for example, `braindump-github-release`).
   - On the app's **Overview** page, copy:
     - **Application (client) ID** → `AZURE_CLIENT_ID`
     - **Directory (tenant) ID** → `AZURE_TENANT_ID`
   - Go to **Manage → Certificates & secrets → Client secrets → + New client secret**, create a secret, and copy its **Value** immediately (not the Secret ID) → `AZURE_CLIENT_SECRET`.
5. **Assign the Signing RBAC Role**:
   - Return to your Trusted / Artifact Signing account → **Access control (IAM) → + Add → Add role assignment**.
   - Select **Trusted Signing Certificate Profile Signer** (or **Artifact Signing Certificate Profile Signer**).
   - On the **Members** tab, set **Assign access to** to **User, group, or service principal** (not Managed identity).
   - Click **+ Select members**, search for and select your App Registration, click **Select**, and finish with **Review + assign**.
6. **Add Repository Secrets in GitHub**:
   - In your GitHub repo, go to **Settings → Secrets and variables → Actions → Repository secrets → New repository secret** and add all 6 Azure secrets (plus the 2 updater key secrets) below.

## Required GitHub Actions Secrets (Microsoft Trusted Signing)

Configure these repository secrets in **Settings → Secrets and variables → Actions** before running `task release`:

| Secret | Purpose |
| :--- | :--- |
| `AZURE_CLIENT_ID` | App registration / service principal client ID with the **Trusted Signing Certificate Profile Signer** role |
| `AZURE_TENANT_ID` | Microsoft Entra ID tenant ID |
| `AZURE_CLIENT_SECRET` | Client secret for the service principal |
| `AZURE_SIGNING_ENDPOINT` | Regional Trusted Signing endpoint (for example, `https://eus.codesigning.azure.net/`) |
| `AZURE_SIGNING_ACCOUNT_NAME` | Trusted Signing account name |
| `AZURE_SIGNING_CERT_PROFILE_NAME` | Certificate profile name |
| `UPDATER_SIGNING_KEY` | Ed25519 private key (base64, generated via `task updater:keygen`) for signing `manifest.json` and release binaries |
| `UPDATER_PUBLIC_KEY` | Matching Ed25519 public key (base64) embedded into release binaries to verify auto-updates |

## Cutting a Release

1. Ensure `VERSION` contains the target bare semantic version (`X.Y.Z`, no `v` or `-dev`).
2. Ensure all changes are merged and pushed to `main`, and your local working tree is clean and matches `origin/main`.
3. Run:
   ```bash
   task release
   ```
4. After the workflow completes, pull `main` to pick up the automated `VERSION` patch-bump commit.
