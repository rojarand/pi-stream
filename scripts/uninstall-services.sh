#!/usr/bin/env bash
# Remove all pi-stream services from RP1 (data such as the database is kept).
# Orchestration only: all removal logic lives in the project scripts.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
"$ROOT_DIR/pi-streamer/scripts/uninstall-service.sh"
"$ROOT_DIR/pi-signaling-server/scripts/uninstall-service.sh"
"$ROOT_DIR/pi-account-server/scripts/uninstall-service.sh"
