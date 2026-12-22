#!/usr/bin/env bash
# Install all pi-stream services on RP1. Orchestration only: all installation logic lives in the
# project scripts. Order matters: the account server creates the database and the token keys
# that the signaling server needs.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
"$ROOT_DIR/pi-account-server/scripts/install-service.sh"
"$ROOT_DIR/pi-signaling-server/scripts/install-service.sh"
"$ROOT_DIR/pi-streamer/scripts/install-service.sh"
