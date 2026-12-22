# pi-account-server service

Application-level operations of `pi-account-server`. Architecture, API, tokens and data model are
defined in [docs/TECHNICAL_SPECIFICATION.md](../../docs/TECHNICAL_SPECIFICATION.md) (sections 3.1,
5, 6, 7, 9.3 and 14); this file does not repeat them.

## Runtime contract

- Binary: `/opt/pi-stream/bin/pi-account-server`
- Unit: `pi-account-server.service` (after and requiring `postgresql.service`), `Nice=10`
- Listener: `0.0.0.0:8090` until Caddy fronts it
- Database: PostgreSQL database `pistream` owned by the service user, reached through the Unix
  socket with peer authentication (no password). Migrations are embedded and applied at startup.
  `pistream_test` is used only by the tests.
- Token signing key: `/etc/pi-stream/token-signing.pem` (mode 0600, service user); its public key
  `/etc/pi-stream/token-public.pem` is read by `pi-signaling-server`
- Flags written into the unit by the installer: `-signaling-url ws://<PUBLIC_HOST>:8080/v1/ws`
  (handed to clients), `-signaling-internal-url http://127.0.0.1:8080` (machine revocation)
- Backups: `pi-stream-db-backup.timer` dumps the database nightly at 03:30 to
  `/var/backups/pi-stream/`, keeping 7 days
- Logs: `journalctl -u pi-account-server`

## Operations

From the repository checkout on the development machine:

```sh
pi-account-server/scripts/install-service.sh    # test, build, install/upgrade (PostgreSQL, keys, unit, backup timer)
pi-account-server/scripts/test-on-pi.sh         # all tests on RP1, including PostgreSQL
pi-account-server/scripts/uninstall-service.sh  # remove the service; keeps the database, backups and keys
```

The installer creates the keys only if they do not exist yet. Replacing the key pair signs out all
viewers and disconnects all machines until they obtain new tokens; restart the signaling server
after a key change so that it reads the new public key.

TURN credentials are handed out only when the unit is started with `-turn` and
`-turn-secret-file` (coturn is not installed yet, spec section 14).
