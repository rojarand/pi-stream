#!/usr/bin/env bash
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
install_dir="$1"; port="$2"; service_user="$(id -un)"
sudo install -d -m 0755 "$install_dir/bin" /etc/pi-stream
sudo install -m 0755 /tmp/pi-signaling-server.new "$install_dir/bin/pi-signaling-server"
sudo rm -f /tmp/pi-signaling-server.new
sudo tee /etc/systemd/system/pi-signaling-server.service >/dev/null <<EOF
[Unit]
Description=pi-stream WebRTC signaling server
After=network-online.target
Wants=network-online.target
[Service]
Type=simple
User=$service_user
ExecStart=$install_dir/bin/pi-signaling-server -addr 0.0.0.0:$port
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now pi-signaling-server.service
REMOTE
