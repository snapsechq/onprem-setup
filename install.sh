#!/usr/bin/env bash
set -euo pipefail

# Snapsec On-Premises Installer
# Usage:
#   curl -fsSL https://admin.snapsec.co/admin/install.sh | bash
#   curl -fsSL https://admin.snapsec.co/admin/install.sh | bash -s -- --deployment-token <token>

ADMIN_URL="${SNAPSEC_ADMIN_URL:-https://admin.snapsec.co}"
INSTALL_BIN="/usr/local/bin/snapsec-ctl"

detect_os() {
  case "$(uname -s)" in
    Linux*)  echo "linux" ;;
    Darwin*) echo "darwin" ;;
    *)
      echo "Unsupported OS: $(uname -s)" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64)   echo "amd64" ;;
    aarch64|arm64)  echo "arm64" ;;
    *)
      echo "Unsupported architecture: $(uname -m)" >&2
      exit 1
      ;;
  esac
}

OS="$(detect_os)"
ARCH="$(detect_arch)"
DOWNLOAD_URL="${ADMIN_URL%/}/admin/api/v1/releases/snapsec-ctl/download?os=${OS}&arch=${ARCH}"

echo "Downloading snapsec-ctl (${OS}/${ARCH}) from ${DOWNLOAD_URL}..."
TMP_BIN="$(mktemp)"
trap 'rm -f "$TMP_BIN"' EXIT

curl -fsSL "$DOWNLOAD_URL" -o "$TMP_BIN"
chmod +x "$TMP_BIN"

if [ "$(id -u)" -eq 0 ]; then
  mv "$TMP_BIN" "$INSTALL_BIN"
else
  sudo mv "$TMP_BIN" "$INSTALL_BIN"
fi

echo "Installed snapsec-ctl to ${INSTALL_BIN}"
"$INSTALL_BIN" version || true

if [ "$#" -gt 0 ]; then
  exec "$INSTALL_BIN" install "$@"
fi

echo ""
echo "Next step:"
echo "  sudo snapsec-ctl install --deployment-token <your-deployment-token>"
