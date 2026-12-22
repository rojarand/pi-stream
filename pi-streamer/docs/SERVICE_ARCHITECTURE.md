# pi-streamer service

Application-level operations of `pi-streamer`. Responsibilities, pairing, the session and capture
model and the measured limits are defined in
[docs/TECHNICAL_SPECIFICATION.md](../../docs/TECHNICAL_SPECIFICATION.md) (sections 3.3, 6.2, 6.4,
8.3 and 10); this file does not repeat them.

## Runtime contract

- Binary: `/opt/pi-stream/bin/pi-streamer`
- Unit: `pi-streamer.service`, user in group `video`
- Configuration: `/etc/pi-stream/streamer.env` (`PI_STREAM_ACCOUNT_URL`, `PI_STREAM_ARGS`)
- Machine credential: `/var/lib/pi-stream/machine.json` (mode 0600), written by `pi-streamer pair`.
  Until it exists the service waits and logs how to pair.
- Account server: `http://127.0.0.1:8090`; the signaling URL and ICE servers come from it
- Cameras: discovered automatically (V4L2 capture devices with H.264 output); `/dev/video*` is
  rescanned every 10 s while connected
- Logs: `journalctl -u pi-streamer`; while a camera is open a `camera /dev/videoN: ... fps ...
  dropped ... sessions` line appears every 10 s

## Operations

```sh
pi-streamer/scripts/install-service.sh            # test, build, install/upgrade and restart
pi-streamer/scripts/pair.sh XXXX-XXXX [name]      # pair with the account that created the code
pi-streamer/scripts/pair.sh XXXX-XXXX name -force # pair again after the machine was removed
pi-streamer/scripts/uninstall-service.sh          # remove the service (keeps the credential)
ssh <pi> 'sudo journalctl -u pi-streamer -f'
```

Installer settings: `MAX_SESSIONS` (default 2 for `PI_TARGET=pi`, 4 for `pi64`) and
`STREAMER_ARGS` for other flags, for example `STREAMER_ARGS='-width 1280 -height 720 -bitrate
2500000'`. To change them later, edit `/etc/pi-stream/streamer.env` and restart the service.

The camera device must expose H.264 through V4L2 (`v4l2-ctl -d /dev/video0 --list-formats-ext`).
The installer does not modify camera drivers, firewall rules or WebRTC transport security.
