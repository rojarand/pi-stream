#!/usr/bin/env bash
# Pair RP1's pi-streamer with an account: create a pairing code in pi-viewer, then run
#   pi-streamer/scripts/pair.sh XXXX-XXXX [machine name]
# The credential is stored in /var/lib/pi-stream/machine.json; the user's login never reaches the Pi.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
ACCOUNT_PORT="${ACCOUNT_PORT:-$ACCOUNT_PORT_DEFAULT}"
if [ $# -lt 1 ]; then
  echo "usage: $0 PAIRING-CODE [machine name] [-force]" >&2
  exit 2
fi
code="$1"; name="${2:-}"; force="${3:-}"
args=(-code "$code" -account-url "http://127.0.0.1:$ACCOUNT_PORT" -state-dir /var/lib/pi-stream)
[ -n "$name" ] && args+=(-name "$name")
[ "$force" = "-force" ] && args+=(-force)
ssh -o BatchMode=yes "$PI_SSH" "/opt/pi-stream/bin/pi-streamer pair $(printf '%q ' "${args[@]}")"
