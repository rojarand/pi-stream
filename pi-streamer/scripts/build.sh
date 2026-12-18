#!/usr/bin/env bash
# Build pi-streamer for the configured Raspberry Pi target.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
case "$PI_TARGET" in
  pi) target=pi; binary=pi-streamer ;;
  pi64) target=pi64; binary=pi-streamer-arm64 ;;
  *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;;
esac
make -C "$ROOT_DIR/pi-streamer" test "$target"
printf 'Built %s/%s\n' "$ROOT_DIR/pi-streamer" "$binary"
