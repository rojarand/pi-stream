#!/usr/bin/env bash
# Build and run the signaling server on this machine.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PORT="${PORT:-$PORT_DEFAULT}"
make -C "$ROOT_DIR/pi-signaling-server" build
exec "$ROOT_DIR/pi-signaling-server/pi-signaling-server" -addr "${ADDR:-:$PORT}"
