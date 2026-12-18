# pi-stream

Live video from a Raspberry Pi camera (or another Linux device with a V4L2 H.264 camera) to Android,
iOS and browser viewers over WebRTC.

```text
Pi camera --> pi-streamer ==== WebRTC media (H.264) ====> pi-viewer (Android / iOS / browser)
                  |                                            |
                  +--- WebSocket ---> pi-signaling-server <----+
                         (offer / answer / ICE candidates only, never media)
```

| Directory | What it is |
| --- | --- |
| `pi-signaling-server/` | Go WebSocket signaling server. Relays messages between the peers of a room (`/join?room=...`). |
| `pi-streamer/` | Go sender for the Pi. Reads hardware-encoded H.264 from V4L2 and publishes it with WebRTC (pion). Also contains a plain HTML viewer (`index.html`). See [pi-streamer/README.md](pi-streamer/README.md). |
| `pi-viewer/` | Kotlin Multiplatform viewer for Android, iOS and the browser (Kotlin/Wasm). See [pi-viewer/README.md](pi-viewer/README.md). |
| `run-servers.sh` | Builds and starts the signaling server on this machine and pi-streamer on the Pi. |

## Prerequisites

On the development machine (macOS or Linux):

- Go (`brew install go`) for the servers.
- For the viewer: Android Studio with Android SDK 37, Xcode (iOS), Google Chrome (browser).
- ssh access to the Pi with a key (no password prompt). The scripts default to
  `rpi1-ssh`.

On the Pi: a camera with a hardware H.264 encoder on `/dev/video0` (for example the Raspberry Pi
camera with the `bcm2835_v4l2` driver). Go is not needed on the Pi; the binary is cross-compiled.

The development machine, the Pi and the viewers should be on the same local network. There is no
TURN server.

## Quick start

### 1. Start the servers

```sh
./run-servers.sh
```

This builds and tests both Go programs and starts `pi-signaling-server` on port 8080. It then
copies `pi-streamer` to the Pi (`~/tmp/pi-streamer`) and starts it there, connected to this
machine's LAN address. It prints the server address for each kind of viewer and follows both logs.
Ctrl+C stops both servers.

Other modes:

```sh
./run-servers.sh --detach   # start both and leave them running in the background
./run-servers.sh status     # show whether each one is running
./run-servers.sh stop       # stop both
```

Settings (environment variables):

| Variable | Default | Meaning |
| --- | --- | --- |
| `PI_SSH` | `rpi1-ssh` | ssh destination of the Pi |
| `PI_DIR` | `tmp` | directory on the Pi (relative to the home directory) |
| `PI_TARGET` | `pi` | `pi` for 32-bit Raspberry Pi OS (ARMv6, works on every Pi), `pi64` for 64-bit |
| `PORT` | `8080` | signaling server port |
| `ROOM` | `default` | signaling room |
| `SIGNAL_HOST` | detected | address the Pi uses to reach this machine |
| `STREAMER_ARGS` | | extra pi-streamer flags, for example `"-width 1280 -height 720 -bitrate 2500000"` |

Example: `PI_SSH=pi@raspberrypi.local ROOM=garden ./run-servers.sh`.

Logs: `.run/pi-signaling-server.log` on this machine, `~/tmp/pfd2.log` on the Pi. A healthy streamer
logs `camera: 30.0 fps ... 0 dropped` every 10 seconds.

### 2. Open a viewer

Use **one viewer at a time** per room. pi-streamer serves one viewer, and the signaling server
sends its offers to everyone in the room, so two viewers take the stream from each other.

| Viewer | How to start | Signaling server to enter |
| --- | --- | --- |
| Browser (pi-viewer) | `cd pi-viewer && ./gradlew :webApp:wasmJsBrowserDevelopmentRun`, then open <http://localhost:8081> | `ws://localhost:8080` (default) |
| Android emulator | `cd pi-viewer && ./gradlew :androidApp:installDebug`, or run `androidApp` in Android Studio | `ws://10.0.2.2:8080` (default) |
| iOS Simulator | open `pi-viewer/iosApp/iosApp.xcodeproj` in Xcode and run on a simulator | `ws://localhost:8080` (default) |
| Phone or tablet on the LAN | as above, on the device | `ws://<this machine's LAN IP>:8080` (printed by `run-servers.sh`) |
| Plain HTML page | open `pi-streamer/index.html` in a browser | `localhost:8080` |

Enter the room (`default`) and tap **Connect**. Video should appear within a couple of seconds.
The status line under the video shows the resolution, frame rate and packet loss (for example
`638 × 480 · 30 fps · 0 packets lost`).

On Android 17 and later the app asks for local network access ("Nearby devices") on the first
Connect. Allow it, or the app cannot reach the LAN. On a real iPhone, iOS asks for local network
access on the first connection; running on a device needs `TEAM_ID` in
`pi-viewer/iosApp/Configuration/Config.xcconfig`.

## Install as Raspberry Pi services

For a persistent installation that starts at boot, install both Go applications as systemd services on the reference Raspberry Pi:

```sh
PI_SSH=rpi1-ssh ./scripts/install-services.sh
```

The installer runs tests, cross-compiles for ARMv6 by default, installs the binaries under `/opt/pi-stream/bin`, configures the signaling server on port 8080, configures the streamer to use the colocated signaling server, and enables both services. For 64-bit Raspberry Pi OS use `PI_TARGET=pi64`. Set `ROOM`, `PORT`, `VIDEO_DEVICE` or `STREAMER_ARGS` before invoking the installer to customize the deployment. Remote passwordless `sudo` is required.

Service documentation and operational details are in [pi-signaling-server/docs/SERVICE_ARCHITECTURE.md](pi-signaling-server/docs/SERVICE_ARCHITECTURE.md) and [pi-streamer/docs/SERVICE_ARCHITECTURE.md](pi-streamer/docs/SERVICE_ARCHITECTURE.md).

```sh
ssh rpi1-ssh 'sudo systemctl status pi-signaling-server pi-streamer'
ssh rpi1-ssh 'sudo journalctl -u pi-signaling-server -u pi-streamer -f'
PI_SSH=rpi1-ssh ./scripts/uninstall-services.sh
```

## Running the servers manually

```sh
# Signaling server on this machine
cd pi-signaling-server && make test build && ./pi-signaling-server -addr :8080

# pi-streamer: build, copy, start on the Pi (stop the old process before copying)
cd pi-streamer && make test pi
ssh rpi1-ssh 'pkill -x pi-streamer; sleep 1'
scp pi-streamer rpi1-ssh:tmp/pi-streamer
ssh rpi1-ssh 'cd tmp; nohup ./pi-streamer -signal-addr "ws://<this-machine-ip>:8080/join?room=default" > pfd2.log 2>&1 < /dev/null &'
```

Use `pkill -x pi-streamer`, not `pkill -f`, over ssh: `-f` also matches the ssh shell itself.

## Tests

```sh
cd pi-signaling-server && make test
cd pi-streamer && make test
cd pi-viewer && ./gradlew :shared:allTests      # Android host, iOS simulator and wasmJs (headless Chrome)
```

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| Viewer stays on "Connecting media" and later shows "No media after 15 s" | Another viewer is connected to the same room (an app left open on the emulator, simulator or another browser tab). Close it. Otherwise check that the viewer can reach the Pi on the network. |
| "Cannot connect to the signaling server" | Wrong address (the emulator needs `10.0.2.2`, a phone needs the LAN IP), the servers are not running (`./run-servers.sh status`), or on Android local network access was denied. |
| `run-servers.sh`: "pi-streamer did not connect" | The Pi cannot reach this machine: a firewall blocks port 8080, or the detected address is wrong. Set `SIGNAL_HOST`. |
| `run-servers.sh`: "port 8080 is used by another program" | Stop that program or use `PORT=8090` (and enter that port in the viewer). |
| Low or uneven frame rate | The Pi 1 has a single slow core. Do not run `htop` or `strace` on it while streaming. See `AGENTS.md` for the debugging recipes. |
| The IP addresses changed | The LAN uses DHCP. `run-servers.sh` detects this machine's address each time. Check the Pi's address with your router or `ping raspberrypi.local` and set `PI_SSH`. |
