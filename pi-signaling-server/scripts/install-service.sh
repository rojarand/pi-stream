#!/usr/bin/env bash
# Install pi-signaling-server as a systemd service on RP1. It verifies tokens with the account
# server's public key (/etc/pi-stream/token-public.pem, created by pi-account-server's installer).
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
PORT="${PORT:-$PORT_DEFAULT}"
INSTALL_DIR="${INSTALL_DIR:-/opt/pi-stream}"
case "$PI_TARGET" in pi) target=armv6 ;; pi64) target=arm64 ;; *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;; esac
PI_TARGET="$PI_TARGET" "$ROOT_DIR/pi-signaling-server/scripts/build.sh"
scp -q -o BatchMode=yes "${ROOT_DIR}/pi-signaling-server/pi-signaling-server-${target}" "$PI_SSH:/tmp/pi-signaling-server.new"
ssh -o BatchMode=yes "$PI_SSH" "bash -s -- $(printf '%q %q' "$INSTALL_DIR" "$PORT")" <<'REMOTE'
set -euo pipefail
install_dir="$1"; port="$2"; user="$(id -un)"
if [ ! -f /etc/pi-stream/token-public.pem ]; then
  echo "error: /etc/pi-stream/token-public.pem is missing; install pi-account-server first" >&2
  exit 1
fi
sudo install -d -m 0755 "$install_dir/bin" /etc/pi-stream
sudo install -m 0755 /tmp/pi-signaling-server.new "$install_dir/bin/pi-signaling-server"
rm -f /tmp/pi-signaling-server.new
unit="$(mktemp)"
cat > "$unit" <<UNIT
[Unit]
Description=pi-stream WebRTC signaling server
After=network-online.target
Wants=network-online.target
[Service]
Type=simple
User=$user
ExecStart=$install_dir/bin/pi-signaling-server -addr 0.0.0.0:$port -token-public-keys /etc/pi-stream/token-public.pem
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
UNIT
sudo install -m 0644 "$unit" /etc/systemd/system/pi-signaling-server.service
rm -f "$unit" /etc/pi-stream/signaling.env 2>/dev/null || sudo rm -f /etc/pi-stream/signaling.env # unused leftover of an older installer
sudo systemctl daemon-reload
sudo systemctl enable pi-signaling-server.service
# restart (not just enable --now) so that a redeployed binary takes effect
sudo systemctl restart pi-signaling-server.service
REMOTE
