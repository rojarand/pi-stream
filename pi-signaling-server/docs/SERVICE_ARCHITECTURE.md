# Service architecture

`pi-signaling-server` is designed to run as the `pi-signaling-server.service` systemd unit on the Raspberry Pi. It is the signaling control plane only: WebSocket messages contain SDP, ICE candidates and room metadata; media never passes through this process.

## Runtime contract

- Binary: `/opt/pi-stream/bin/pi-signaling-server`
- Configuration: `/etc/pi-stream/signaling.env`
- Listener: `0.0.0.0:8080` by default
- Logs: systemd journal (`journalctl -u pi-signaling-server`)
- Startup: after `network-online.target`
- Failure handling: systemd restarts it after three seconds
- Security: no-new-privileges and a non-root login user

The service is intentionally colocated with the camera streamer on the reference Raspberry Pi. The streamer connects to `ws://127.0.0.1:8080/join?room=<room>`, while viewers connect to the Pi's LAN address. If signaling is hosted elsewhere, the streamer service can still be configured with a different signaling URL, but the installer defaults to the colocated topology.

When a peer disconnects, the server immediately sends a `leave` message to the remaining room peers. This lets the streamer close its WebRTC session and release the camera without waiting for ICE timeout detection, which can take approximately 30 seconds.

## Installation

From the repository checkout on a development machine with Go and SSH access:

```sh
PI_SSH=rpi1-ssh ./scripts/install-services.sh
```

Use `PI_TARGET=pi64` for a 64-bit Raspberry Pi OS installation. The script runs both Go test suites, cross-compiles, copies the binaries, installs both units, enables them at boot and starts them. Remote passwordless sudo is required.

Useful operations:

```sh
ssh rpi1-ssh 'sudo systemctl status pi-signaling-server pi-streamer'
ssh rpi1-ssh 'sudo journalctl -u pi-signaling-server -u pi-streamer -f'
PI_SSH=rpi1-ssh ./scripts/uninstall-services.sh
```

The signaling port can be changed during installation with `PORT=8081`; enter the matching `ws://<pi-address>:8081` URL in the viewer. The default room is changed with `ROOM=garden`.
