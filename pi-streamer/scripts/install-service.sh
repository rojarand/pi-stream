#!/usr/bin/env bash
# Install pi-streamer as a systemd service on RP1. The machine identity is created once with
# scripts/pair.sh; until then the service waits for it.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"; PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
ACCOUNT_PORT="${ACCOUNT_PORT:-$ACCOUNT_PORT_DEFAULT}"
ACCOUNT_URL="${ACCOUNT_URL:-http://127.0.0.1:$ACCOUNT_PORT}"
INSTALL_DIR="${INSTALL_DIR:-/opt/pi-stream}"; STREAMER_ARGS="${STREAMER_ARGS:-}"
case "$PI_TARGET" in pi) target=pi; binary=pi-streamer ;; pi64) target=pi64; binary=pi-streamer-arm64 ;; *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;; esac
# Concurrent viewer limit. The Raspberry Pi 1 handles 2 sessions at 640x480@30 (measured, spec section 8.3).
case "$PI_TARGET" in pi) MAX_SESSIONS="${MAX_SESSIONS:-2}" ;; *) MAX_SESSIONS="${MAX_SESSIONS:-4}" ;; esac
STREAMER_ARGS="-max-sessions $MAX_SESSIONS${STREAMER_ARGS:+ $STREAMER_ARGS}"
PI_TARGET="$PI_TARGET" "$ROOT_DIR/pi-streamer/scripts/build.sh"
scp -q -o BatchMode=yes "$ROOT_DIR/pi-streamer/$binary" "$PI_SSH:/tmp/pi-streamer.new"
args=$(printf '%q ' "$INSTALL_DIR" "$ACCOUNT_URL" "$STREAMER_ARGS")
ssh -o BatchMode=yes "$PI_SSH" "bash -s -- $args" <<'REMOTE'
set -euo pipefail
install_dir="$1"; account_url="$2"; streamer_args="$3"; user="$(id -un)"
sudo install -d -m 0755 "$install_dir/bin" /etc/pi-stream
sudo install -m 0755 /tmp/pi-streamer.new "$install_dir/bin/pi-streamer"; rm -f /tmp/pi-streamer.new
# Machine credential (written by `pi-streamer pair`), readable only by the service user.
sudo install -d -m 0700 -o "$user" /var/lib/pi-stream
env_file="$(mktemp)"
cat > "$env_file" <<ENV
PI_STREAM_ACCOUNT_URL=$account_url
PI_STREAM_ARGS=$streamer_args
ENV
sudo install -m 0644 "$env_file" /etc/pi-stream/streamer.env
rm -f "$env_file"
unit="$(mktemp)"
cat > "$unit" <<UNIT
[Unit]
Description=pi-stream V4L2 WebRTC camera streamer
After=network-online.target pi-account-server.service pi-signaling-server.service
Wants=network-online.target
[Service]
Type=simple
User=$user
Group=video
SupplementaryGroups=video
EnvironmentFile=-/etc/pi-stream/streamer.env
ExecStart=/bin/sh -c 'exec $install_dir/bin/pi-streamer -account-url "\$PI_STREAM_ACCOUNT_URL" -state-dir /var/lib/pi-stream \$PI_STREAM_ARGS'
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
UNIT
sudo install -m 0644 "$unit" /etc/systemd/system/pi-streamer.service
rm -f "$unit"
sudo systemctl daemon-reload
sudo systemctl enable pi-streamer.service
# restart (not just enable --now) so that a redeployed binary takes effect
sudo systemctl restart pi-streamer.service
REMOTE
