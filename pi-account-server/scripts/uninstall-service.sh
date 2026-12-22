#!/usr/bin/env bash
# Remove the pi-account-server service and its backup timer from RP1. The database, the backups
# and the token signing keys are kept; remove them by hand if they are really no longer needed.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
ssh -o BatchMode=yes -o ConnectTimeout=10 "$PI_SSH" 'bash -s' <<'REMOTE'
set -euo pipefail
sudo systemctl disable --now pi-account-server.service pi-stream-db-backup.timer 2>/dev/null || true
sudo rm -f /etc/systemd/system/pi-account-server.service /etc/systemd/system/pi-stream-db-backup.service \
  /etc/systemd/system/pi-stream-db-backup.timer /opt/pi-stream/bin/pi-account-server
sudo systemctl daemon-reload
echo "Kept: database pistream, /var/backups/pi-stream, /etc/pi-stream/token-*.pem"
REMOTE
