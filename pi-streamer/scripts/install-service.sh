#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"; PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
PORT="${PORT:-$PORT_DEFAULT}"; ROOM="${ROOM:-$ROOM_DEFAULT}"; VIDEO_DEVICE="${VIDEO_DEVICE:-/dev/video0}"
INSTALL_DIR="${INSTALL_DIR:-/opt/pi-stream}"; STREAMER_ARGS="${STREAMER_ARGS:-}"
case "$PI_TARGET" in pi) target=pi; binary=pi-streamer ;; pi64) target=pi64; binary=pi-streamer-arm64 ;; *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;; esac
PI_TARGET="$PI_TARGET" "$ROOT_DIR/pi-streamer/scripts/build.sh"
scp -q -o BatchMode=yes "$ROOT_DIR/pi-streamer/$binary" "$PI_SSH:/tmp/pi-streamer.new"
args=$(printf '%q ' "$INSTALL_DIR" "$PORT" "$ROOM" "$VIDEO_DEVICE" "$STREAMER_ARGS")
ssh -o BatchMode=yes "$PI_SSH" "bash -s -- $args" <<'REMOTE'
set -euo pipefail
install_dir="$1"; port="$2"; room="$3"; device="$4"; streamer_args="$5"; service_user="$(id -un)"
sudo install -d -m 0755 "$install_dir/bin" /etc/pi-stream
sudo install -m 0755 /tmp/pi-streamer.new "$install_dir/bin/pi-streamer"; sudo rm -f /tmp/pi-streamer.new
sudo tee /etc/pi-stream/streamer.env >/dev/null <<EOF
PI_STREAM_SIGNAL_ADDR=ws://127.0.0.1:$port/join?room=$room
PI_STREAM_VIDEO_DEVICE=$device
PI_STREAM_ARGS=$streamer_args
EOF
sudo tee /etc/systemd/system/pi-streamer.service >/dev/null <<EOF
[Unit]
Description=pi-stream V4L2 WebRTC camera streamer
After=network-online.target pi-signaling-server.service
Wants=network-online.target
Requires=pi-signaling-server.service
[Service]
Type=simple
User=$service_user
Group=video
SupplementaryGroups=video
EnvironmentFile=-/etc/pi-stream/streamer.env
ExecStart=/bin/sh -c 'exec $install_dir/bin/pi-streamer -signal-addr "\$PI_STREAM_SIGNAL_ADDR" -video-device "\$PI_STREAM_VIDEO_DEVICE" \$PI_STREAM_ARGS'
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload; sudo systemctl enable --now pi-streamer.service
REMOTE
