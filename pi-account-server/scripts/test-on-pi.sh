#!/usr/bin/env bash
# Run the pi-account-server tests on RP1, including the PostgreSQL tests against the separate
# pistream_test database (spec section 13.1: database tests run on RP1). Needs install-service.sh
# to have run once (it creates the database).
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
make -C "$ROOT_DIR/pi-account-server" test-armv6
scp -q -o BatchMode=yes "$ROOT_DIR/pi-account-server/pi-account-server-armv6.test" "$PI_SSH:/tmp/pi-account-server.test"
ssh -o BatchMode=yes "$PI_SSH" 'cd /tmp && PISTREAM_TEST_DATABASE_URL="postgres:///pistream_test?host=/var/run/postgresql" ./pi-account-server.test -test.count=1 -test.v 2>&1 | grep -E "^(=== RUN|--- |PASS|FAIL|ok)" ; status=${PIPESTATUS[0]}; rm -f /tmp/pi-account-server.test; exit $status'
