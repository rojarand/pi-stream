# pi-stream

Live video from a Raspberry Pi camera (or another Linux device with a V4L2 H.264 camera) to the
owner's Android, iOS and browser viewers over WebRTC, with accounts and machine pairing.

```text
                 HTTP (REST)                        HTTP (REST)
  pi-viewer  <-------------->  pi-account-server  <-------------->  pi-streamer (Pi + camera)
 (Android/iOS/                   (PostgreSQL)                              |
   browser)          WebSocket                          WebSocket          |
      +------------------->  pi-signaling-server  <-----------------------+
      |                  (offer / answer / ICE only, never media)          |
      +=================== WebRTC media (H.264), direct ===================+
```

| Directory | What it is |
| --- | --- |
| `pi-account-server/` | Go REST service: accounts, sign-in, machine pairing, camera inventory, stream permissions. PostgreSQL. |
| `pi-signaling-server/` | Go WebSocket service: presence and WebRTC signaling between viewers and machines. |
| `pi-streamer/` | Go program on the Pi: reads hardware-encoded H.264 from V4L2 and sends it with WebRTC (pion). See [pi-streamer/README.md](pi-streamer/README.md). |
| `pi-viewer/` | Kotlin Multiplatform viewer for Android, iOS and the browser (Kotlin/Wasm). See [pi-viewer/README.md](pi-viewer/README.md). |
| `pi-common/` | Go library shared by the three Go programs (token format, message types). |
| `scripts/` | `install-services.sh` / `uninstall-services.sh`: install or remove all services on the Pi. |
| `config/development.sh` | Shared defaults for all scripts (Pi ssh destination, ports). |
| `docs/TECHNICAL_SPECIFICATION.md` | Technical specification of the whole system. |

## Prerequisites

The Pi runs everything. The development machine (macOS or Linux) only builds, deploys and runs the
viewer test clients; it runs no server. It needs:

- Go (`brew install go`) to cross-compile the servers.
- For the viewer: Android Studio with Android SDK 37, Xcode (iOS), Google Chrome (browser).
- ssh access to the Pi with a key (no password prompt) and passwordless `sudo` on the Pi. The
  scripts use `PI_SSH` (default in `config/development.sh`).

On the Pi: a camera with a hardware H.264 encoder on `/dev/video0` (for example the Raspberry Pi
camera with the `bcm2835_v4l2` driver). Go is not needed on the Pi; the binaries are
cross-compiled. The installer adds PostgreSQL from the distribution's packages.

The Pi and the viewers should be on the same local network. There is no TURN server and no HTTPS
yet (they need a domain and router port forwarding).

## Quick start

### 1. Install the services on the Pi

```sh
./scripts/install-services.sh
```

This runs the Go tests, cross-compiles, and installs and starts three systemd services on the Pi:
`pi-account-server` (port 8090, with PostgreSQL, token keys and a nightly database backup),
`pi-signaling-server` (port 8080) and `pi-streamer`. Run it again after a code change to redeploy;
each project also has its own `scripts/install-service.sh`.

Settings (environment variables, defaults in `config/development.sh`):

| Variable | Default | Meaning |
| --- | --- | --- |
| `PI_SSH` | `zebul@192.168.0.213` | ssh destination of the Pi |
| `PUBLIC_HOST` | host of `PI_SSH` | address viewers use to reach the Pi |
| `PI_TARGET` | `pi` | `pi` for 32-bit Raspberry Pi OS (ARMv6, works on every Pi), `pi64` for 64-bit |
| `PORT`, `ACCOUNT_PORT` | `8080`, `8090` | signaling and account server ports |
| `MAX_SESSIONS` | `2` (`pi`), `4` (`pi64`) | concurrent viewers per machine |
| `STREAMER_ARGS` | | extra pi-streamer flags, for example `"-width 1280 -height 720 -bitrate 2500000"` |

### 2. Create an account and pair the Pi

1. Start a viewer (next section), choose **Create an account**, and sign in.
2. Tap **Pair a machine**. The app shows a code such as `K7QM-3XPD`, valid for 10 minutes.
3. Pair the Pi with it:

   ```sh
   pi-streamer/scripts/pair.sh K7QM-3XPD "Living room"
   ```

The machine appears in the app within a few seconds, with its camera ("Raspberry Pi camera").
Rename it or the camera in the app.

### 3. Watch

| Viewer | How to start |
| --- | --- |
| Browser | `cd pi-viewer && ./gradlew :webApp:wasmJsBrowserDevelopmentRun`, then open <http://localhost:8081> |
| Android emulator | `cd pi-viewer && ./gradlew :androidApp:installDebug`, or run `androidApp` in Android Studio |
| iOS Simulator | open `pi-viewer/iosApp/iosApp.xcodeproj` in Xcode and run on a simulator |
| Phone or tablet on the LAN | as above, on the device |

Tap **Watch** next to the camera. Video appears within a couple of seconds; the line under the
video shows the resolution, frame rate and packet loss (for example
`638 × 480 · 30 fps · 0 packets lost`). The Pi 1 serves two viewers at a time; a third one gets
"The machine is busy".

All viewers use the account server set in `pi-viewer/gradle.properties`
(`pistream.accountServer`); it hands out the signaling address.

On Android 17 and later the app asks for local network access ("Nearby devices") at startup. Allow
it, or the app cannot reach the LAN. On a real iPhone, iOS asks for local network access on the
first connection; running on a device needs `TEAM_ID` in
`pi-viewer/iosApp/Configuration/Config.xcconfig`.

Status and logs:

```sh
ssh <pi> 'sudo systemctl status pi-account-server pi-signaling-server pi-streamer'
ssh <pi> 'sudo journalctl -u pi-account-server -u pi-signaling-server -u pi-streamer -f'
```

While a viewer watches, a healthy streamer logs `camera /dev/video0: 30.0 fps ... 0 dropped` every
10 seconds. Without a viewer the camera is off. Remove all services with
`./scripts/uninstall-services.sh` (the database and the machine credential are kept).

Service details: the `docs/SERVICE_ARCHITECTURE.md` of each application.

## Running the streamer manually (debugging)

To try pi-streamer flags without reinstalling the service. Stop the service first, because the
camera can only be opened once:

```sh
cd pi-streamer && make test pi
ssh <pi> 'sudo systemctl stop pi-streamer; pkill -x pi-streamer; sleep 1'
scp pi-streamer <pi>:tmp/pi-streamer
ssh <pi> 'cd tmp; nohup ./pi-streamer -state-dir /var/lib/pi-stream > pfd2.log 2>&1 < /dev/null &'
# afterwards: ssh <pi> 'pkill -x pi-streamer; sudo systemctl start pi-streamer'
```

Use `pkill -x pi-streamer`, not `pkill -f`, over ssh: `-f` also matches the ssh shell itself.

## Tests

```sh
cd pi-common && go test ./...
cd pi-account-server && make test               # in-memory store
pi-account-server/scripts/test-on-pi.sh         # all account server tests on the Pi, including PostgreSQL
cd pi-signaling-server && make test
cd pi-streamer && make test
cd pi-viewer && ./gradlew :shared:allTests      # Android host, iOS simulator and wasmJs (headless Chrome)
```

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| "Cannot reach the account server" on the sign-in screen | The services are not running (`systemctl status` above), the address in `pi-viewer/gradle.properties` is wrong, or on Android local network access was denied. |
| The machine stays offline after pairing | Check `journalctl -u pi-streamer`: it logs the pairing state and connection errors. |
| "The machine is busy" | The Pi already serves `MAX_SESSIONS` viewers. Stop another viewer. |
| Viewer shows "No media after 15 s" | The viewer cannot reach the Pi over the network (WebRTC needs the same LAN until TURN exists). |
| `install-services.sh` fails at ssh or `sudo` | The Pi needs key-based ssh (no password prompt) and passwordless `sudo`. Check `ssh <pi> sudo -n true`. |
| Low or uneven frame rate | The Pi 1 has a single slow core. Do not run `htop` or `strace` on it while streaming. See `AGENTS.md` for the debugging recipes. |
| The Pi's IP address changed | The LAN uses DHCP. Set `PI_SSH`/`PUBLIC_HOST` and `pistream.accountServer`, then reinstall the services and rebuild the viewer. |
