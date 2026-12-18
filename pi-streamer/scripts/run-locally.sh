#!/usr/bin/env bash
# Build and run pi-streamer on this machine.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PORT="${PORT:-$PORT_DEFAULT}"; ROOM="${ROOM:-$ROOM_DEFAULT}"
SIGNAL_HOST="${SIGNAL_HOST:-127.0.0.1}"
SIGNAL_ADDR="${SIGNAL_ADDR:-ws://$SIGNAL_HOST:$PORT/join?room=$ROOM}"
VIDEO_DEVICE="${VIDEO_DEVICE:-/dev/video0}"
STREAMER_ARGS="${STREAMER_ARGS:-}"
make -C "$ROOT_DIR/pi-streamer" build
# shellcheck disable=SC2086
exec "$ROOT_DIR/pi-streamer/pi-streamer" -signal-addr "$SIGNAL_ADDR" -video-device "$VIDEO_DEVICE" $STREAMER_ARGS
