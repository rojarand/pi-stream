# pi-stream - Agent Guide

This file tells agents **how to work** in this repository: process rules, environment, runbook,
pitfalls. **What** the system is and must become (architecture, scope, protocols, technology
decisions, deployment, known limitations, milestone and acceptance criteria) is defined only in
[`docs/TECHNICAL_SPECIFICATION.md`](docs/TECHNICAL_SPECIFICATION.md), the single source of truth.
This file links to it instead of repeating it. Read the spec before any non-trivial change. If you
find a statement here that restates or contradicts the spec, delete it here and keep the spec
correct.

## 1. Working rules

### Scope and decisions

- The spec's milestone (section 16), technology decisions (section 12) and out-of-scope list
  (section 19) are binding. Check them before choosing a library, adding a component or expanding
  scope.
- Open decisions (spec section 18) are decided explicitly with the user: present trade-offs, prefer
  the smallest viable option, record the outcome in the spec.

### How to change things

- Inspect first: read the relevant code and docs. Docs can be stale; the code is the truth for
  current behavior.
- Evolve the implementation as described in spec section 15 (incremental, stream stays working).
- Protocol changes follow spec section 9 (all participants change together, with tests).
- Each Go project is its own module. Run Go commands from its directory.
- Do not commit binaries, build output, `local.properties`, signing material or secrets.

### Specifications must follow the change

Every change request made in a session is part of the architecture specification. When a request
changes behavior, deployment, interfaces, runtime responsibilities or operational procedures,
update `docs/TECHNICAL_SPECIFICATION.md` (system level) and/or the affected application's `docs/`
(application level, must not contradict the spec) in the same change. Do not leave architecture
decisions only in chat or code comments. Operational know-how for agents (sections 3-6 below)
belongs in this file.

Scripts follow the contract in spec section 14.

### Verification and reporting

- Build and test what you touch; run an end-to-end check whenever media or signaling behavior can
  be affected (section 4).
- Never report a build, test or E2E check as passing unless it was executed and passed.
- Reports include: what was inspected, what changed (files, applications), decisions and
  rationale, commands run and their real results per target (Android, iOS, Wasm, Go), known issues,
  unverified behavior and remaining acceptance criteria. Distinguish implemented, tested and
  verified. The rule for unverified criteria is in spec section 16.

## 2. Repository map

| Path | Contents |
| --- | --- |
| `docs/TECHNICAL_SPECIFICATION.md` | System specification (single source of truth). |
| `config/development.sh` | Shared script defaults (`PI_SSH`, `PUBLIC_HOST`, `PI_TARGET`, `PORT`, `ACCOUNT_PORT`). |
| `pi-common/` | Go library: `auth` (Ed25519 JWTs), `protocol` (signaling and REST types). Used via `replace`. |
| `pi-account-server/` | Go REST service, `migrations/`, `docs/`, `scripts/` (incl. `test-on-pi.sh`). |
| `pi-signaling-server/` | Go v1 signaling hub (`v1.go`), `docs/`, `scripts/`. |
| `pi-streamer/` | Go sender, `README.md` (flags), `docs/`, `scripts/` (incl. `pair.sh`). |
| `pi-viewer/` | `shared/`, `androidApp/`, `iosApp/`, `webApp/`. `README.md`: build, run, test. |

Where to look in the code:

- `pi-account-server/server.go` (handlers, rate limits), `store_postgres.go` (SQL), `security.go`
  (Argon2id, secrets, TURN credentials), `pairing.go` (codes, limiter); tests use
  `store_memory_test.go` and run the same API flow against PostgreSQL on RP1.
- `pi-signaling-server/v1.go`: hello/auth, presence, stream routing, grant checks, revoke endpoint.
- `pi-streamer/streamer.go`: main loop (tokens, inventory, signaling, sessions); `pipeline.go`:
  one capture per camera fanned out to per-session queues; `session.go`: one viewer
  `PeerConnection`; `cameras.go`: discovery; `account.go`: REST client and credential file;
  `video_capture.go`: V4L2 and encoder controls; `h264_sps.go`: SPS rewrite for `-crop-right`.
- `pi-viewer/shared/src/commonMain/kotlin/com/pistream/viewer/`: `presentation/LiveConnection.kt`
  (signaling connection), `presentation/StreamSession.kt` (one stream), `auth/AuthManager.kt`,
  `api/AccountApi.kt`, `presentation/AppViewModel.kt`, `ui/` screens. Tested in `commonTest` with
  fakes (`Fakes.kt`).
- `pi-viewer/shared/src/{androidMain,iosMain,wasmJsMain}/.../webrtc/`: platform `WebRtcEngine`
  implementations. `ui/VideoSurface.*.kt`: native renderers.

What is implemented today, and its known limitations, is in spec section 15.

## 3. Hardware, network and environment

- **RP1** (reference Pi): `ssh zebul@192.168.0.213` (default `PI_SSH` in `config/development.sh`;
  `rpi1-ssh` is only a zsh alias for this ssh command, not an ssh host, so it does not work as
  `PI_SSH` or in `ssh`/`scp` arguments). Raspberry Pi Model B Rev 2: ARMv6, one core at 700 MHz, 364 MB RAM,
  Raspbian 13 32-bit, wired Ethernet. Camera `/dev/video0` (`bcm2835_v4l2`/mmal) with a hardware H.264
  encoder. Build with `make pi` (GOARM=6). There is no Go on RP1: always cross-compile.
- RP1 audio (checked 2026-12-22): no capture device (`arecord -l` is empty, nothing on USB). `libasound2`,
  `libopus0` and ffmpeg with `libopus` are installed; no PipeWire or PulseAudio.
- **rpi5** (`zebul@192.168.0.217`; `rpi5-ssh` is a zsh alias): Raspberry Pi 5 of the user. **Not used
  by this project** (no camera, no microphone, no hardware H.264 encoder). It runs the user's own
  Docker, Nix and Tailscale services; do not touch it.
- RP1 is also the backend host (spec section 14). On 2026-12-22: Raspbian 13 (trixie) armv6l,
  258 MB RAM available while streaming, 11 GB free on the SD card, passwordless `sudo`, public IPv4
  of the home connection `78.9.236.250`.
- RP1 CPU is tight: 40-60% while streaming 640x480@30 at 1.5 Mbit/s. `htop`, `strace` or per-frame
  logging cause visible frame drops.
- The Mac only compiles, runs build-time tests, deploys and hosts test clients (emulator,
  simulator, browser). Never start a project service on it (spec section 13.1).
- LAN `192.168.0.0/24`, DHCP, so addresses can change. Check RP1's address before relying on it.
- `~/tmp/run.sh` on RP1 is the user's own old launch command; do not rely on it. The user may be
  logged into RP1 at the same time as you.
- On RP1, ad-hoc binaries live in `~/tmp` (`pi-streamer`; `play-from-disk2` is an obsolete old
  name). Installed services live in `/opt/pi-stream/bin` with configuration in `/etc/pi-stream/`.
- `pi-streamer/go.mod` declares `go 1.26.1`; the Mac has Homebrew Go (1.27 at the time of writing).
- ffmpeg/ffprobe are on the Mac and on RP1; `python3` is on RP1.

## 4. Runbook (Mac builds -> RP1 runs -> viewer)

Everything runs on RP1 as systemd services: account server `:8090`, signaling `:8080`, streamer.
Viewers use `pistream.accountServer` from `pi-viewer/gradle.properties`.

```sh
# Build, test and deploy (repeat after every Go change). The installers restart the services.
./scripts/install-services.sh                    # account server, signaling server, streamer
pi-streamer/scripts/install-service.sh           # only one of them
pi-account-server/scripts/test-on-pi.sh          # account server tests incl. PostgreSQL, on RP1

# Logs and status. Healthy streamer: "camera /dev/video0: 30.0 fps ... 0 dropped" every 10 s while watched.
ssh zebul@192.168.0.213 'sudo journalctl -u pi-account-server -u pi-signaling-server -u pi-streamer -f'

# Pairing (code from the app's "Pair a machine", or from the API as below)
pi-streamer/scripts/pair.sh XXXX-XXXX RP1 [-force]

# Viewers (see pi-viewer/README.md)
cd pi-viewer && ./gradlew :androidApp:installDebug
cd pi-viewer && ./gradlew :webApp:wasmJsBrowserDevelopmentRun   # http://localhost:8081
# iOS: build with xcodebuild (pi-viewer/README.md) and install; bundle ID org.finanteq.multiplatform.iosApp
```

Driving the API with curl (sign in, list machines, create a pairing code):

```sh
API=http://192.168.0.213:8090
AT=$(curl -s -X POST $API/v1/sessions -d '{"email":"...","password":"..."}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["accessToken"])')
curl -s -H "Authorization: Bearer $AT" $API/v1/machines
curl -s -X POST -H "Authorization: Bearer $AT" $API/v1/pairing-codes
```

Accounts for testing: never commit passwords. Ask the user for an account, or register a new one
and give the user its password at the end of the session.

Manual streamer run on RP1 for debugging (for example to try flags). Stop the service first, the
camera can only be opened once:

```sh
cd pi-streamer && make test pi
ssh zebul@192.168.0.213 'sudo systemctl stop pi-streamer; pkill -x pi-streamer; sleep 1'
scp pi-streamer zebul@192.168.0.213:tmp/pi-streamer
ssh zebul@192.168.0.213 'cd tmp; nohup ./pi-streamer -state-dir /var/lib/pi-stream > pfd2.log 2>&1 < /dev/null &'
ssh zebul@192.168.0.213 'tail -f tmp/pfd2.log'
# afterwards: ssh zebul@192.168.0.213 'pkill -x pi-streamer; sudo systemctl start pi-streamer'
```

Rules learned the hard way:

- Stop with `pkill -x pi-streamer`. Never `pkill -f pi-streamer` over ssh: it kills the ssh shell.
- Kill the old process **before** `scp` ("text file busy" or the old process keeps running).
- Use `nohup` and `< /dev/null` for background processes over ssh.
- RP1 serves at most 2 viewers (`-max-sessions 2`); stop other viewers before measuring:
  `adb shell am force-stop com.pistream.viewer`, `xcrun simctl terminate <udid>
  org.finanteq.multiplatform.iosApp` (the iOS bundle ID differs from Android's since the "Use
  known iOS profile" commit), other browser tabs.
- `wasmJsBrowserDevelopmentRun` is not continuous: restart it after code changes, or use `-t`.

### E2E verification

- Healthy video (WebRTC `inbound-rtp`): `framesDecoded` +~30/s, `keyFramesDecoded` +~1/s,
  `packetsLost` 0, low `pliCount`, `jitterBufferDelay/jitterBufferEmittedCount` about 20-40 ms,
  resolution 638x480 (640 minus 2 px crop). pi-viewer shows a summary on every target, for example
  "638 × 480 · 30 fps · 0 packets lost". For full stats in Chrome use `chrome://webrtc-internals`.
- Also test: streamer restart (machine offline, then online), Stop/Watch, page reload, signaling
  server restart (automatic reconnect), machine removal and re-pairing, a second viewer.
- Browser (pi-viewer Wasm) with Playwright: `npm i playwright`,
  `chromium.launch({ channel: 'chrome', headless: false })`; old scripts in `/tmp` are gone, so
  recreate them. Find elements with `page.getByRole('button' | 'textbox', { name: ... })` and click
  with `page.mouse.click` at the bounding box center (the Compose canvas intercepts pointer
  events). Wait about 400 ms after focusing a field and type with `{ delay: 40 }`; faster input
  loses keystrokes. Each `browser.newContext()` is a separate sign-in (separate localStorage), which
  gives independent viewers for multi-viewer tests. Poll
  `document.querySelector('video').getVideoPlaybackQuality().totalVideoFrames` (+30/s).
- Android emulator: `adb shell input tap <x> <y>` (positions from `adb exec-out uiautomator dump
  /dev/tty`), `adb shell input text ...`, submit the password with `KEYCODE_ENTER` (`KEYCODE_BACK`
  leaves the app). Read the stats line "638 × 480 · 30 fps · 0 packets lost" from the dump, but do
  not dump in a tight loop: it stalls the emulator. Rotate with
  `adb shell settings put system user_rotation 1`. The emulator decodes at 20-26 fps (software
  decoder); the streamer's own log shows whether frames were really dropped.
- An emulator that has run for hours degrades (seconds-long Binder calls, ANR of the app at
  startup, "System UI isn't responding"). Check `adb shell am start -W` (healthy: about 2 s
  `TotalTime`); if it is much slower, cold-boot it (`adb emu kill`, then start with
  `-no-snapshot-load`). ANR traces are in `adb bugreport` (`FS/data/anr/`); the image is not
  rootable.
- iOS Simulator: no Simulator.app GUI with Xcode 27 here and `simctl` cannot tap. Use the AXe CLI
  release binary (`https://github.com/cameroncooke/AXe/releases`, unpack to `/tmp/axe`; Homebrew is
  Nix-managed and refuses untrusted taps). The release binary is unsigned and macOS kills it
  (exit 137) until it is ad-hoc signed: `codesign -s - --force` on `axe` and on each framework in
  `Frameworks/`. Compose exposes each text field and its label with the same accessibility label,
  so `axe tap --label` is ambiguous: take the frame from `axe describe-ui --udid <udid>` and use
  `axe tap -x X -y Y`, then `axe type 'text'`. Screenshots: `xcrun simctl io <udid> screenshot
  out.png` (take it twice if it shows an older frame). After installing, check that the running
  app is the new build (`simctl get_app_container` and the bundle ID).

## 5. Pitfalls (do not regress)

- Writing scripts from a shell: a heredoc whose body contains a line with only its own delimiter
  (for example a script that itself uses `<<EOF`) ends early, and the rest runs on the Mac. Write
  script files with the file tool, and inside remote scripts use distinct delimiters (`REMOTE`,
  `UNIT`, `CONF`).
- `systemctl enable --now` does not restart a running service; installers must `restart`, or a
  redeployed binary does not take effect.
- gorilla/websocket: a connection is unusable after a read deadline expires. Tests that wait for
  "no message" must read in a goroutine and wait on a channel.

- `blackjack/webcam`:
  - `ReadFrame()` re-queues the V4L2 buffer before you copy it, so the frame can be overwritten
    mid-copy. Use `GetFrame()`, copy, then `ReleaseFrame()`.
  - Default buffer count is 256 (about 8.5 s of latency). Call `SetBufferCount` before
    `StartStreaming`.
  - `WaitForFrame(timeout)` takes **seconds**.
- bcm2835 encoder controls:
  - Real IDs: `h264_i_frame_period=0x990a66`, `repeat_sequence_header=0x9909e2`,
    `force_key_frame=0x9909e5`, `h264_profile=0x990a6b`, `h264_level=0x990a67`,
    `video_bitrate=0x9909cf`. (`0x990904` "GOP size" does not exist.)
  - Set profile and level before `STREAMON`. Controls persist across opens.
  - Without `repeat_sequence_header=1`, late joiners can never decode.
  - SPS/PPS can arrive in their own buffer; merge them into the next picture.
- Pion:
  - `TrackLocalStaticSample` advances RTP timestamps for packet-less samples and derives them from
    `Duration` (drift). Use `TrackLocalStaticRTP` with an own `rtp.Packetizer` and capture-time
    timestamps.
  - `RegisterDefaultInterceptors` is required for NACK and RTCP sender reports.
  - Read RTCP from the `RTPSender` (`ReadRTCP`) for interceptors and to see PLI/FIR.
- Password hashing (Argon2id) takes about 1.7 s of CPU on RP1; the account server runs with
  `Nice=10` so that streaming keeps its frame rate during sign-ins.
- WebRTC on the viewers:
  - Send local candidates only after the offer. Pion starts gathering in `SetLocalDescription`; a
    candidate sent before the offer was dropped by viewers (or applied to their previous
    connection), leaving only the srflx candidate and breaking LAN ICE.
  - A browser with a remote description cannot apply a restarted sender's offer: use a fresh
    `RTCPeerConnection`.
  - Do not pre-add `recvonly` transceivers on the answerer; they are not matched to the offer's
    m-lines.
  - Android `SurfaceViewRenderer` in Compose stretches to its given size; `SCALE_ASPECT_FIT` does
    not letterbox. Size it from `onFrameResolutionChanged` (`VideoSurface.android.kt`).
  - `HtmlElementView` elements draw above the Compose canvas: `Modifier.clip` does not apply (use
    CSS `border-radius`) and Compose content cannot overlay them.
- Pi camera image: the ISP produces a bright last column (1-2 px) at every resolution. Fixed by SPS
  cropping (`-crop-right`, default 2), verified with `ffprobe -f h264`.
- RP1 frame drops: before blaming code, check `top`, `pgrep -a strace`, `pgrep -a htop`,
  `vcgencmd get_throttled` (was `0x0`; 700 MHz, about 50 C).

## 6. Debugging recipes on RP1

```sh
v4l2-ctl -d /dev/video0 -l                      # encoder/camera controls and values
v4l2-ctl -d /dev/video0 --list-formats-ext      # formats (H264, YU12, MJPG, ...)
# raw capture without the app (stop pi-streamer first: the device is exclusive)
v4l2-ctl -d /dev/video0 --set-fmt-video=width=640,height=480,pixelformat=H264
v4l2-ctl -d /dev/video0 --stream-mmap --stream-count=60 --stream-to=/tmp/cap.h264
# scp it back and inspect: ffprobe -f h264 cap.h264 ; ffmpeg -i cap.h264 -f null -
```
