#!/usr/bin/env bash
# Remove the pi-signaling-server systemd service from the configured Raspberry Pi.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
ssh -o BatchMode=yes -o ConnectTimeout=10 "$PI_SSH" 'bash -s' <<'REMOTE'
set -euo pipefail
sudo systemctl disable --now pi-signaling-server.service 2>/dev/null || true
sudo rm -f /etc/systemd/system/pi-signaling-server.service /opt/pi-stream/bin/pi-signaling-server
sudo systemctl daemon-reload
REMOTE
