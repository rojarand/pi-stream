# pi-signaling-server service

Application-level operations of `pi-signaling-server`. The protocol, authentication, presence
and routing rules are defined in
[docs/TECHNICAL_SPECIFICATION.md](../../docs/TECHNICAL_SPECIFICATION.md) (sections 3.2, 6.4, 9.2 and
10); this file does not repeat them.

## Runtime contract

- Binary: `/opt/pi-stream/bin/pi-signaling-server`
- Unit: `pi-signaling-server.service`
- Listener: `0.0.0.0:8080` (`PORT` at install time); endpoints `GET /v1/ws` and
  `POST /internal/v1/machines/{id}/revoke`
- Token verification: `-token-public-keys /etc/pi-stream/token-public.pem`, created by the
  `pi-account-server` installer (install that first). The file may hold several keys (rotation).
- State: in memory only; a restart drops all connections and the clients reconnect by themselves
- Logs: `journalctl -u pi-signaling-server`

## Operations

```sh
pi-signaling-server/scripts/install-service.sh    # test, build, install/upgrade and restart
pi-signaling-server/scripts/uninstall-service.sh  # remove the service
ssh <pi> 'sudo journalctl -u pi-signaling-server -f'
```
