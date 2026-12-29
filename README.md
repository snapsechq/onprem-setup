# Snapsec On-Premises Deployment

This guide covers deploying, upgrading, rolling back, and managing a Snapsec on-premises instance using **`snapsec-ctl`**.

---

## Prerequisites

- **OS:** Linux (Ubuntu, Debian, RHEL/CentOS, etc. with `systemd` for daemon mode) or macOS
- **Runtime:** Docker Engine & Docker Compose (`docker compose`)
- **Tools:** `curl`, `tar`, and `sudo` / root access

---

## Deployment Flow

### 1. Obtain a Deployment Token from Your Admin

Ask your Snapsec administrator to create a deployment in the **Admin Console** (`https://admin.snapsec.co`) and share:

- Your **Deployment Token** (`inst_...`)
- (Optional) Your **Release Channel** (`stable` or `rc`, defaults to `stable`)

---

### 2. Install `snapsec-ctl`

Download and install the `snapsec-ctl` CLI to `/usr/local/bin/snapsec-ctl`:

```bash
curl -fsSL https://admin.snapsec.co/admin/install.sh | bash
```

Verify the installation:

```bash
snapsec-ctl version
```

---

### 3. Install the On-Premises Bundle

Run `snapsec-ctl install` with your deployment token:

```bash
sudo snapsec-ctl install --deployment-token <your-deployment-token>
```

This will automatically:
1. Fetch the latest release bundle (`.tar.gz`) for your channel and verify its SHA-256 checksum.
2. Extract `docker-compose.yaml`, `.env.example`, `configs/`, `scripts/`, and `images.tar` into `/opt/snapsec` (configurable with `--install-dir`).
3. Load the bundled `snapsec/*:latest` Docker images (`docker load -i images.tar`).
4. Initialize `/opt/snapsec/.env` from `.env.example` (if not already present) and start services (`docker compose up -d`).
5. Register and start the `snapsec-ctl.service` systemd daemon to send heartbeats, host telemetry, and receive remote actions/licenses.

> **Already running Snapsec?** Use `enroll` instead to connect an existing deployment and start the heartbeat daemon:
> ```bash
> sudo snapsec-ctl enroll --deployment-token <your-deployment-token>
> ```

---

## Upgrading & Rollback

### Remote Upgrade (from Admin Console)

An administrator can click **Dispatch Upgrade** on your instance in the Admin Console. On the next heartbeat, `snapsec-ctl` automatically pulls and applies the latest release bundle and reports the result (`completed` or `failed`) back to the Admin Console.

### Manual CLI Upgrade

```bash
# Upgrade to the latest release on your configured channel
sudo snapsec-ctl upgrade

# Or target a specific version
sudo snapsec-ctl upgrade --version v1.2.0
```

During an upgrade, `snapsec-ctl`:
- Snapshots your current `docker-compose.yaml`, `.env`, `configs/`, and `scripts/` to `/opt/snapsec/.backups/<timestamp>-<version>/` (**previous backups are never deleted**).
- Keeps previous Docker images while loading and starting the new bundle.
- Prunes superseded `snapsec/*` images only after the new containers boot cleanly; if startup fails, it automatically restores the backup.

### Rollback

If an upgrade causes issues, restore a previous configuration snapshot:

```bash
# List available configuration backups
sudo snapsec-ctl rollback --list

# Roll back to the most recent backup
sudo snapsec-ctl rollback

# Or roll back to a specific backup
sudo snapsec-ctl rollback --backup <backup-folder-name>
```

---

## Uninstalling

Stop containers, disable/remove `snapsec-ctl.service`, remove local config, and remove the `snapsec-ctl` binary:

```bash
sudo snapsec-ctl uninstall
```

To also remove Docker volumes and the `/opt/snapsec` installation directory:

```bash
sudo snapsec-ctl uninstall --purge
```

---

## Licensing & License Bundles

Snapsec supports two licensing delivery modes managed from the Admin Console:

1. **Connected Mode (Automatic via Heartbeat / Push):**
   - When `snapsec-ctl` sends heartbeats, any license issued or reissued for your instance in the Admin Console is delivered automatically in the heartbeat response (or pushed directly).
   - Revoking a license in the Admin Console propagates on heartbeat (`revoked: true`).

2. **Air-Gapped / Offline License Packs (`.zip`):**
   - For offline or manually managed environments, the Admin Console generates a downloadable **License Pack** (`.zip`) containing:
     - `instance-license.json` — RSA-SHA256 signed instance-level license (`customer`, `partner`, or `freeuse`)
     - `org-licenses/normal/*.json` — Signed standard organization licenses from your instance pool
     - `org-licenses/msp/*.json` — Signed MSP organization licenses (if allocated)
     - `public-key.pem` — RSA public key used to verify license signatures offline
     - `manifest.json` — Pack metadata (instance ID, edition, org pool counts, generation timestamp)

---

## Configuration & Diagnostics

- **Environment file:** Edit `/opt/snapsec/.env` (e.g. `BASE_URL`, `MONGODB_PASS`, `REDIS_PASS`, SMTP settings) and apply changes with:
  ```bash
  cd /opt/snapsec && sudo docker compose up -d
  ```
- **Check CLI, daemon, and container status:**
  ```bash
  sudo snapsec-ctl status
  ```
- **Send an immediate heartbeat:**
  ```bash
  sudo snapsec-ctl heartbeat
  ```
- **View daemon logs:**
  ```bash
  sudo journalctl -u snapsec-ctl -f
  ```
