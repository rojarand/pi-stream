#!/usr/bin/env bash
# Install pi-account-server as a systemd service on RP1, together with its PostgreSQL database,
# token signing keys and nightly database backup (spec sections 5, 6.3 and 14).
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT_DIR/config/development.sh"
PI_SSH="${PI_SSH:-$PI_SSH_DEFAULT}"
PI_TARGET="${PI_TARGET:-$PI_TARGET_DEFAULT}"
PORT="${PORT:-$PORT_DEFAULT}"
ACCOUNT_PORT="${ACCOUNT_PORT:-$ACCOUNT_PORT_DEFAULT}"
PUBLIC_HOST="${PUBLIC_HOST:-$PUBLIC_HOST_DEFAULT}"
SIGNALING_URL="${SIGNALING_URL:-ws://$PUBLIC_HOST:$PORT/v1/ws}"
INSTALL_DIR="${INSTALL_DIR:-/opt/pi-stream}"
case "$PI_TARGET" in pi) target=armv6 ;; pi64) target=arm64 ;; *) echo 'PI_TARGET must be pi or pi64' >&2; exit 1 ;; esac
PI_TARGET="$PI_TARGET" "$ROOT_DIR/pi-account-server/scripts/build.sh"
scp -q -o BatchMode=yes "$ROOT_DIR/pi-account-server/pi-account-server-$target" "$PI_SSH:/tmp/pi-account-server.new"
args=$(printf '%q ' "$INSTALL_DIR" "$ACCOUNT_PORT" "$SIGNALING_URL" "$PORT")
ssh -o BatchMode=yes "$PI_SSH" "bash -s -- $args" <<'REMOTE'
set -euo pipefail
install_dir="$1"; account_port="$2"; signaling_url="$3"; signaling_port="$4"; user="$(id -un)"

# PostgreSQL, tuned for the Raspberry Pi 1 (spec section 14).
if ! command -v pg_lsclusters >/dev/null; then
  sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -q postgresql
fi
conf_dir="$(ls -d /etc/postgresql/*/main/conf.d | sort -V | tail -1)"
tuning="$(mktemp)"
cat > "$tuning" <<'CONF'
# pi-stream: small host (single core, 364 MB RAM)
listen_addresses = 'localhost'
max_connections = 10
shared_buffers = 16MB
work_mem = 2MB
maintenance_work_mem = 16MB
max_worker_processes = 2
max_parallel_workers = 0
max_parallel_workers_per_gather = 0
max_parallel_maintenance_workers = 0
autovacuum_max_workers = 1
min_wal_size = 32MB
max_wal_size = 64MB
CONF
if ! sudo cmp -s "$tuning" "$conf_dir/pi-stream.conf"; then
  sudo install -m 0644 "$tuning" "$conf_dir/pi-stream.conf"
  sudo systemctl restart postgresql
fi
rm -f "$tuning"
# The service user owns the databases and connects through the Unix socket (peer auth, no password).
sudo -u postgres psql -qtAc "SELECT 1 FROM pg_roles WHERE rolname = '$user'" | grep -q 1 || sudo -u postgres createuser "$user"
for db in pistream pistream_test; do
  sudo -u postgres psql -qtAc "SELECT 1 FROM pg_database WHERE datname = '$db'" | grep -q 1 || sudo -u postgres createdb -O "$user" "$db"
done

# Binary and token signing keys. The private key is readable only by the service user.
sudo install -d -m 0755 "$install_dir/bin" /etc/pi-stream
sudo install -m 0755 /tmp/pi-account-server.new "$install_dir/bin/pi-account-server"
rm -f /tmp/pi-account-server.new
if [ ! -f /etc/pi-stream/token-signing.pem ]; then
  keys="$(mktemp -d)"
  "$install_dir/bin/pi-account-server" keygen -private "$keys/token-signing.pem" -public "$keys/token-public.pem"
  sudo install -m 0600 -o "$user" "$keys/token-signing.pem" /etc/pi-stream/token-signing.pem
  sudo install -m 0644 "$keys/token-public.pem" /etc/pi-stream/token-public.pem
  rm -rf "$keys"
fi

unit="$(mktemp)"
cat > "$unit" <<UNIT
[Unit]
Description=pi-stream account server
After=network-online.target postgresql.service
Wants=network-online.target
Requires=postgresql.service
[Service]
Type=simple
User=$user
ExecStart=$install_dir/bin/pi-account-server -addr 0.0.0.0:$account_port -signaling-url $signaling_url -signaling-internal-url http://127.0.0.1:$signaling_port -signing-key /etc/pi-stream/token-signing.pem -database-url postgres:///pistream?host=/var/run/postgresql
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
# Password hashing takes about 1.7 s of CPU on the Pi 1: run below the streamer so video keeps its frame rate.
Nice=10
[Install]
WantedBy=multi-user.target
UNIT
sudo install -m 0644 "$unit" /etc/systemd/system/pi-account-server.service

# Nightly database backup, kept for 7 days.
sudo install -d -m 0750 -o "$user" /var/backups/pi-stream
cat > "$unit" <<UNIT
[Unit]
Description=pi-stream database backup
Requires=postgresql.service
After=postgresql.service
[Service]
Type=oneshot
User=$user
ExecStart=/bin/sh -c 'pg_dump pistream | gzip > /var/backups/pi-stream/pistream-\$\$(date +%%F).sql.gz && find /var/backups/pi-stream -name "pistream-*.sql.gz" -mtime +7 -delete'
UNIT
sudo install -m 0644 "$unit" /etc/systemd/system/pi-stream-db-backup.service
cat > "$unit" <<'UNIT'
[Unit]
Description=Nightly pi-stream database backup
[Timer]
OnCalendar=*-*-* 03:30:00
Persistent=true
[Install]
WantedBy=timers.target
UNIT
sudo install -m 0644 "$unit" /etc/systemd/system/pi-stream-db-backup.timer
rm -f "$unit"

sudo systemctl daemon-reload
sudo systemctl enable --now pi-stream-db-backup.timer
sudo systemctl enable pi-account-server.service
# restart (not just enable --now) so that a redeployed binary takes effect
sudo systemctl restart pi-account-server.service
REMOTE
echo "pi-account-server installed on $PI_SSH (http://$PUBLIC_HOST:$ACCOUNT_PORT, signaling URL for clients $SIGNALING_URL)"
