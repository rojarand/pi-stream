# Service architecture

`pi-streamer` runs as `pi-streamer.service`, a systemd-managed producer of live H.264 media from the Raspberry Pi V4L2 camera. It is an offerer in the WebRTC session and sends media directly to the viewer. The colocated signaling service is used only for SDP and ICE exchange.

## Runtime contract

- Binary: `/opt/pi-stream/bin/pi-streamer`
- Configuration: `/etc/pi-stream/streamer.env`
- Camera: `/dev/video0` by default
- Signaling: `ws://127.0.0.1:8080/join?room=default` by default
- Logs: systemd journal (`journalctl -u pi-streamer`)
- Startup: after `network-online.target` and `pi-signaling-server.service`
- Failure handling: systemd restarts it after three seconds
- Permissions: runs as the installing SSH user with supplementary `video` group access; it does not request camera or microphone access from viewers

The camera is opened and V4L2 streaming starts only after a viewer join notification is received. When the session ends or signaling disconnects, the camera is stopped and its device is released. While no viewer is connected, no camera device is open and no capture goroutine is active. During an active session the process drains the V4L2 capture queue and keeps a bounded frame queue, so viewers receive current video rather than stale frames. Hardware H.264 encoding and WebRTC behavior remain in the Go application; systemd only provides lifecycle, startup ordering and restart behavior.

## Installation and configuration

The repository-level installer builds for the target Pi and installs both services:

```sh
PI_SSH=rpi1-ssh ./scripts/install-services.sh
```

Common installation overrides:

```sh
PI_TARGET=pi64 ROOM=garden VIDEO_DEVICE=/dev/video0 \
  STREAMER_ARGS='-width 1280 -height 720 -bitrate 2500000' \
  ./scripts/install-services.sh
```

`STREAMER_ARGS` is written to `/etc/pi-stream/streamer.env`. To change settings after installation, edit that file and restart:

```sh
ssh rpi1-ssh 'sudoedit /etc/pi-stream/streamer.env && sudo systemctl restart pi-streamer'
```

## Operations

```sh
ssh rpi1-ssh 'sudo systemctl status pi-streamer'
ssh rpi1-ssh 'sudo journalctl -u pi-streamer -f'
ssh rpi1-ssh 'sudo systemctl restart pi-streamer'
```

The camera must expose H.264 through V4L2 and the service account must be able to read it. Verify with `v4l2-ctl -d /dev/video0 --list-formats-ext`. The installer does not modify camera drivers, firewall rules or WebRTC transport security.
