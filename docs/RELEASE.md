# Release Process

Brain Dump uses a single-source-of-truth [`VERSION`](../VERSION) file, build-time `-dev` suffix injection via [`Taskfile.yml`](../Taskfile.yml), and an atomic GitHub Actions release pipeline ([`.github/workflows/release.yml`](../.github/workflows/release.yml)).

## Architecture & Flow

```mermaid
flowchart LR
  Dev["Developer runs task release<br/>(clean, up-to-date main)"] --> Dispatch["gh workflow run release.yml --ref main"]
  Dispatch --> Validate["validate job:<br/>Check VERSION X.Y.Z &amp; tag vX.Y.Z unused"]
  Validate --> BuildLinux["build: linux/amd64<br/>RELEASE=true task build"]
  Validate --> BuildWin["build: windows/amd64<br/>RELEASE=true task build +<br/>Microsoft Trusted Signing"]
  Validate --> BuildMac["build: darwin/arm64<br/>RELEASE=true task package"]
  BuildLinux --> Publish["publish job:<br/>SHA256SUMS.txt, GitHub Release &amp; tag vX.Y.Z"]
  BuildWin --> Publish
  BuildMac --> Publish
  Publish --> Bump["Increment patch VERSION (X.Y.Z+1)<br/>Push [skip ci] commit to main"]
```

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

## Cutting a Release

1. Ensure `VERSION` contains the target bare semantic version (`X.Y.Z`, no `v` or `-dev`).
2. Ensure all changes are merged and pushed to `main`, and your local working tree is clean and matches `origin/main`.
3. Run:
   ```bash
   task release
   ```
4. After the workflow completes, pull `main` to pick up the automated `VERSION` patch-bump commit.
