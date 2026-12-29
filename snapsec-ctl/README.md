# `snapsec-ctl` — Snapsec On-Premises CLI

`snapsec-ctl` is the Go CLI and systemd heartbeat daemon for installing, enrolling, upgrading, and uninstalling Snapsec on-premises deployments.

## Installation

Install the prebuilt binary via `install.sh`:

```bash
curl -fsSL https://admin.snapsec.co/admin/install.sh | bash
```

## Usage

```bash
# Fresh installation (downloads bundle, loads images, starts docker compose, registers systemd daemon)
sudo snapsec-ctl install --deployment-token <token>

# Enroll an already-running instance and start the heartbeat daemon
sudo snapsec-ctl enroll --deployment-token <token>

# Upgrade to the latest or a specific release
sudo snapsec-ctl upgrade
sudo snapsec-ctl upgrade --version v1.2.0

# Check status / send a manual heartbeat
sudo snapsec-ctl status
sudo snapsec-ctl heartbeat

# Uninstall (add --purge to also remove volumes, install dir, and config)
sudo snapsec-ctl uninstall
sudo snapsec-ctl uninstall --purge
```

### Common Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--deployment-token` | — | Instance deployment token from the Admin Console |
| `--admin-url` | `https://admin.snapsec.co` | Admin service base URL |
| `--channel` | `stable` | Release channel (`stable` or `rc`) |
| `--install-dir` | `/opt/snapsec` | Target directory for compose files and configs |
| `--version` | latest | Target release version (for `install` / `upgrade`) |
| `--no-daemon` | `false` | Skip registering `snapsec-ctl.service` (for `install` / `enroll`) |

## Local Build

```bash
cd snapsec-ctl
go build -o snapsec-ctl ./cmd/snapsec-ctl
```

## Triggering a Release

Releases are built and published to GitHub Releases by [`.github/workflows/release.yaml`](../.github/workflows/release.yaml) using [GoReleaser](.goreleaser.yaml).

### Option 1: Push a Git Tag

Push either a `snapsec-ctl/v<version>` or `v<version>` tag:

```bash
git tag snapsec-ctl/v1.0.0
git push origin snapsec-ctl/v1.0.0
```

*(or `git tag v1.0.0 && git push origin v1.0.0`)*

### Option 2: Manual Dispatch (`workflow_dispatch`)

1. Open **Actions → Release snapsec-ctl** in GitHub.
2. Click **Run workflow**.
3. Enter the release tag (e.g. `snapsec-ctl/v1.0.0` or `v1.0.0`) and run.

### Published Artifacts

GoReleaser publishes static binaries (`CGO_ENABLED=0`) and checksums to the GitHub Release:

- `snapsec-ctl_<version>_linux_amd64`
- `snapsec-ctl_<version>_linux_arm64`
- `snapsec-ctl_<version>_darwin_amd64`
- `snapsec-ctl_<version>_darwin_arm64`
- `checksums.txt`

Once published, the Admin backend syncs these binaries automatically when a release is created (or via `POST /admin/api/v1/releases/snapsec-ctl/sync`).
