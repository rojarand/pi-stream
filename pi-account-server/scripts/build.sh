#!/usr/bin/env bash
# Test and cross-compile pi-account-server for the configured Raspberry Pi target.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
case "$PI_TARGET" in
  pi) target=armv6 ;;
  pi64) target=arm64 ;;
  *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;;
esac
make -C "$ROOT_DIR/pi-account-server" test "$target"
printf 'Built %s/pi-account-server-%s\n' "$ROOT_DIR/pi-account-server" "$target"
