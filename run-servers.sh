#!/usr/bin/env bash
#
# Runs the pi-stream servers for development:
#   - pi-signaling-server on this machine (port 8080 by default),
#   - pi-streamer on the Raspberry Pi (built here, copied over ssh, started there).
#
# Usage:
#   ./run-servers.sh            build, deploy, start both and follow their logs (Ctrl+C stops both)
#   ./run-servers.sh --detach   same, but leave both running in the background and exit
#   ./run-servers.sh stop       stop both
#   ./run-servers.sh status     show whether each one is running
#
# Configuration (environment variables):
#   PI_SSH        ssh destination of the Pi             (default: zebul@192.168.0.213)
#   PI_DIR        directory on the Pi for the binary    (default: tmp, relative to the Pi user's home)
#   PI_TARGET     Makefile target for the Pi build      (default: pi = ARMv6 32-bit; pi64 for 64-bit OS)
#   PORT          signaling server port                 (default: 8080)
#   ROOM          signaling room                        (default: default)
#   SIGNAL_HOST   address the Pi uses to reach this machine (default: detected from the route to the Pi)
#   STREAMER_ARGS extra pi-streamer flags, for example "-width 1280 -height 720 -bitrate 2500000"
#
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RUN_DIR="$REPO_DIR/.run"
SIGNALING_LOG="$RUN_DIR/pi-signaling-server.log"
SIGNALING_PID="$RUN_DIR/pi-signaling-server.pid"

PI_SSH="${PI_SSH:-zebul@192.168.0.213}"
PI_DIR="${PI_DIR:-tmp}"
PI_TARGET="${PI_TARGET:-pi}"
PI_LOG="pfd2.log"
PORT="${PORT:-8080}"
ROOM="${ROOM:-default}"
STREAMER_ARGS="${STREAMER_ARGS:-}"

SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=5)
PI_HOST="${PI_SSH#*@}"

log() { printf '\033[1m==> %s\033[0m\n' "$*"; }
die() { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }

pi() { ssh "${SSH_OPTS[@]}" "$PI_SSH" "$@"; }

# Address of this machine on the interface that reaches the Pi.
detect_signal_host() {
    if [[ -n "${SIGNAL_HOST:-}" ]]; then
        echo "$SIGNAL_HOST"
        return
    fi
    local address=""
    case "$(uname -s)" in
        Darwin)
            local interface
            interface="$(route -n get "$PI_HOST" 2>/dev/null | awk '/interface:/ {print $2}')"
            [[ -n "$interface" ]] && address="$(ipconfig getifaddr "$interface" 2>/dev/null || true)"
            ;;
        Linux)
            address="$(ip route get "$PI_HOST" 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
            ;;
    esac
    [[ -n "$address" ]] || die "cannot detect this machine's address towards $PI_HOST; set SIGNAL_HOST"
    echo "$address"
}

signaling_running() {
    [[ -f "$SIGNALING_PID" ]] && kill -0 "$(cat "$SIGNALING_PID")" 2>/dev/null
}

stop_signaling() {
    if signaling_running; then
        kill "$(cat "$SIGNALING_PID")" 2>/dev/null || true
        log "Stopped pi-signaling-server"
    fi
    rm -f "$SIGNALING_PID"
}

stop_streamer() {
    # pkill -x matches the process name exactly. Never use pkill -f over ssh: it would match the ssh shell.
    if pi 'pkill -x pi-streamer' 2>/dev/null; then
        log "Stopped pi-streamer on $PI_SSH"
    fi
}

start_signaling() {
    log "Building and testing pi-signaling-server"
    make -C "$REPO_DIR/pi-signaling-server" --no-print-directory -s test build >/dev/null

    stop_signaling
    local listener
    listener="$(lsof -nP -iTCP:"$PORT" -sTCP:LISTEN -t 2>/dev/null | head -1 || true)"
    if [[ -n "$listener" ]]; then
        if [[ "$(ps -o comm= -p "$listener" | xargs basename)" == "pi-signaling-server" ]]; then
            kill "$listener"
            sleep 0.5
        else
            die "port $PORT is used by another program (pid $listener); set PORT"
        fi
    fi

    mkdir -p "$RUN_DIR"
    nohup "$REPO_DIR/pi-signaling-server/pi-signaling-server" -addr ":$PORT" >"$SIGNALING_LOG" 2>&1 </dev/null &
    echo $! >"$SIGNALING_PID"
    sleep 0.5
    signaling_running || { cat "$SIGNALING_LOG" >&2; die "pi-signaling-server did not start"; }
    log "pi-signaling-server listening on :$PORT (log: ${SIGNALING_LOG#"$REPO_DIR/"})"
}

start_streamer() {
    local signal_host="$1"
    local signal_addr="ws://$signal_host:$PORT/join?room=$ROOM"

    pi true || die "cannot ssh to $PI_SSH (key-based login is required)"

    log "Building and testing pi-streamer (make $PI_TARGET)"
    make -C "$REPO_DIR/pi-streamer" --no-print-directory -s test >/dev/null
    make -C "$REPO_DIR/pi-streamer" --no-print-directory -s "$PI_TARGET" >/dev/null
    local binary="$REPO_DIR/pi-streamer/pi-streamer"
    [[ "$PI_TARGET" == "pi64" ]] && binary="$REPO_DIR/pi-streamer/pi-streamer-arm64"

    # Stop the old process first: overwriting a running binary fails with "text file busy".
    stop_streamer
    sleep 1
    log "Copying pi-streamer to $PI_SSH:$PI_DIR/"
    pi "mkdir -p $PI_DIR"
    scp -q "${SSH_OPTS[@]}" "$binary" "$PI_SSH:$PI_DIR/pi-streamer"

    log "Starting pi-streamer on $PI_SSH (signaling $signal_addr)"
    # nohup plus stdin from /dev/null keep it running after ssh returns.
    # Use "cd ...; nohup ... &", not "cd ... && nohup ... &": the latter backgrounds a subshell that keeps
    # the ssh session's output open, so ssh never returns.
    pi "cd $PI_DIR || exit 1; nohup ./pi-streamer -signal-addr '$signal_addr' $STREAMER_ARGS > $PI_LOG 2>&1 < /dev/null &"

    for _ in $(seq 1 20); do
        sleep 0.5
        if pi "grep -q 'Connected to signaling server' $PI_DIR/$PI_LOG" 2>/dev/null; then
            log "pi-streamer connected to the signaling server (log on the Pi: ~/$PI_DIR/$PI_LOG)"
            return
        fi
    done
    pi "tail -20 $PI_DIR/$PI_LOG" >&2 || true
    die "pi-streamer did not connect to $signal_addr (firewall? wrong SIGNAL_HOST?)"
}

print_viewers() {
    local signal_host="$1"
    cat <<EOF

Servers are running. Connect a viewer (one at a time) to room "$ROOM":
  Browser (pi-viewer):  cd pi-viewer && ./gradlew :webApp:wasmJsBrowserDevelopmentRun
                        then open http://localhost:8081 (server ws://localhost:$PORT)
  Browser (plain page): open pi-streamer/index.html, server localhost:$PORT
  Android emulator:     server ws://10.0.2.2:$PORT
  iOS Simulator:        server ws://localhost:$PORT
  Phones on the LAN:    server ws://$signal_host:$PORT

EOF
}

status() {
    if signaling_running; then
        echo "pi-signaling-server: running (pid $(cat "$SIGNALING_PID"), port $PORT)"
    else
        echo "pi-signaling-server: not running"
    fi
    if pi 'pgrep -x pi-streamer >/dev/null' 2>/dev/null; then
        echo "pi-streamer:         running on $PI_SSH"
    else
        echo "pi-streamer:         not running on $PI_SSH (or the Pi is unreachable)"
    fi
}

main() {
    local detach=false
    case "${1:-}" in
        stop) stop_streamer; stop_signaling; return ;;
        status) status; return ;;
        --detach) detach=true ;;
        "") ;;
        -h | --help) sed -n '3,23p' "$0" | sed 's/^# \{0,1\}//'; return ;;
        *) die "unknown argument '$1' (see --help)" ;;
    esac

    command -v go >/dev/null || die "Go is required (brew install go)"
    local signal_host
    signal_host="$(detect_signal_host)"

    start_signaling
    start_streamer "$signal_host"
    print_viewers "$signal_host"

    if $detach; then
        echo "Stop both with: ./run-servers.sh stop"
        return
    fi

    echo "Following logs. Press Ctrl+C to stop both servers."
    # Process substitution keeps $! pointing at tail/ssh themselves, so both can be stopped.
    tail -n 0 -f "$SIGNALING_LOG" > >(sed -u 's/^/[signaling] /') &
    FOLLOW_PIDS="$!"
    # --pid ends the remote tail when pi-streamer stops (a tail without a tty survives a killed ssh).
    ssh "${SSH_OPTS[@]}" "$PI_SSH" "tail -n 0 -f --pid=\$(pgrep -x pi-streamer) $PI_DIR/$PI_LOG" \
        > >(sed -u 's/^/[streamer]  /') &
    FOLLOW_PIDS="$FOLLOW_PIDS $!"
    trap 'echo; kill $FOLLOW_PIDS 2>/dev/null; stop_streamer; stop_signaling; exit 0' INT TERM
    wait
}

main "$@"
