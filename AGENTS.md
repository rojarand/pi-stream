# Project guidance for agents

## Purpose and priorities

This repository is for a signaling server and a video-streaming application that runs on Raspberry Pi and other Linux systems. The goal is to stream video to viewers on mobile devices and in browsers using WebRTC. Treat `play-from-disk2/` as the **main streaming application** and `signaling-server/` as the **main signaling component**. `pi-stream/` and `play-from-disk/` are supporting projects, not the primary implementation. Prefer changes to the main components unless a task explicitly calls for work in a supporting project.

## Directory map

- `play-from-disk2/`: primary Go video sender. Reads hardware-encoded H.264 straight from a V4L2 camera (no ffmpeg) and publishes it via WebRTC (pion v3). Includes the browser receiver pages. See its README for flags.
- `signaling-server/`: Go WebSocket signaling server. Relays signaling messages between peers in a room (`/join?room=...`). Has Go tests.
- `pi-stream/`: supporting/experimental Go streaming implementation with video and audio capture. Do not treat its README or flags as authoritative for `play-from-disk2/`.
- `play-from-disk/`: supporting media files and an executable; not the primary source tree.

Each Go project is its own module. Run Go commands from the relevant directory rather than assuming a root Go module.

## Crucial files

- `play-from-disk2/main.go`: flags, WebRTC API setup (H.264 only, default interceptors for NACK/RTCP), the camera-to-sender frame queue (drops up to the next keyframe if the sender falls behind), and the signaling event loop.
- `play-from-disk2/session.go`: one viewer `PeerConnection`. It sends the offer, applies the answer and ICE candidates, packetizes frames with RTP timestamps from capture time, turns PLI/FIR into encoder keyframes, and waits for a keyframe before sending.
- `play-from-disk2/video_capture.go`: V4L2 capture via `github.com/blackjack/webcam`. It sets encoder controls (profile/level/bitrate/I-frame period/repeat SPS-PPS), uses 8 buffers, and merges SPS/PPS-only buffers into the next picture.
- `play-from-disk2/h264_sps.go` (+ `_test.go`): SPS rewrite that crops the right edge (`-crop-right`).
- `play-from-disk2/signaling.go`: WebSocket client and the `SignalMessage` envelope.
- `play-from-disk2/index.html`: main browser viewer. `receiver-h264.html` is an alternative viewer with the same protocol.
- `signaling-server/main.go`: room routing. When a peer joins, the server sends `{"type":"join"}` to the other room members.

## Signaling protocol

Messages are `{"type", "data", "room"}`. The sender is always the offerer. It sends an `offer` when it connects to the signaling server, when it receives `join` (a viewer joined), and after a session fails or closes. Viewers must create a **new** `RTCPeerConnection` for every offer. `candidate` messages flow both ways and the sender queues them until the answer arrives. The sender handles one viewer at a time: a newly joining viewer replaces the current session. When changing the protocol, update the sender, the server and both receiver pages together.

## Hardware and test setup

- **RP1** (the Raspberry Pi used for testing): `ssh zebul@192.168.0.213` (alias `rpi1-ssh` in `~/.zshrc` on the dev Mac). It is a Raspberry Pi Model B Rev 2: ARMv6, single core at 700 MHz, 364 MB RAM, Raspbian 32-bit, wired Ethernet. Build with `make pi` (GOARM=6). The camera is `/dev/video0` (`bcm2835_v4l2`/mmal), which has a hardware H.264 encoder. List its controls with `v4l2-ctl -d /dev/video0 -l`.
- Another Pi exists as `rpi5-ssh` (`zebul@192.168.0.217`). It is not used by this project so far.
- On RP1 the sender is installed at `~/tmp/play-from-disk2`. `~/tmp/run.sh` holds the user's launch command; check its signaling address before relying on it. Run it in the background with logs, for example: `cd ~/tmp && nohup ./play-from-disk2 -signal-addr "ws://<dev-machine-ip>:8080/join?room=default" > pfd2.log 2>&1 < /dev/null &`.
- Stop it with `pkill -x play-from-disk2`. Do **not** use `pkill -f play-from-disk2` over ssh: it matches and kills the ssh shell itself.
- The signaling server normally runs on the dev machine (`./signaling-server -addr :8080`). The browser opens `play-from-disk2/index.html` as a local file and connects to `localhost:8080`. The dev Mac may need Go installed (`brew install go`).
- The camera's ISP outputs a bright last pixel column even in raw YUV. That is why `-crop-right` defaults to 2.
- E2E check: drive real Chrome with Playwright, click Connect and poll `pc.getStats()` `inbound-rtp` once per second. `framesDecoded` must grow by about 30 every second, with `packetsLost`/`freezeCount` near 0. Also test a sender restart, Disconnect/Connect and a page reload. Watch the sender's 10 s `camera:` stats line: fps, max frame gap, queue depth, dropped frames.
- RP1 has very little CPU (about 40-60% used while streaming 640x480@30 at 1.5 Mbit/s). Anything else running on it, such as `htop` or `strace` attached to the sender, causes visible frame-rate drops. Avoid per-frame logging.

Keep Raspberry Pi and other Linux targets, mobile browser compatibility (Constrained Baseline H.264 works on iOS Safari) and the WebRTC offer/answer/ICE flow in mind. Validate changes with the relevant module's tests and build and, where possible, an end-to-end sender-to-viewer check.

## Network map (home LAN 192.168.0.0/24, DHCP, so IPs may change)

- `192.168.0.213`: RP1 (sender, camera).
- `192.168.0.138`: dev Mac (agent host) at the time of writing. Check with `ipconfig getifaddr en0` or `route get 192.168.0.213`, because the interface may be a USB/Thunderbolt Ethernet (`en9`) rather than `en0`.
- `192.168.0.173`: the user's other machine. `~/tmp/run.sh` on RP1 points its signaling address there, and the user may be ssh'd into RP1 from it at the same time as you.
- `192.168.0.174`: the hardcoded default of `-signal-addr`. It is probably stale, so always pass `-signal-addr` explicitly.

## Runbook (dev Mac -> RP1 -> Chrome)

```sh
# 1. Signaling server on the dev Mac
cd signaling-server && go test ./... && go build -o signaling-server . \
  && (nohup ./signaling-server -addr :8080 > /tmp/signaling.log 2>&1 &)

# 2. Build, deploy and run the sender on RP1
cd play-from-disk2 && make test && make pi
ssh zebul@192.168.0.213 'pkill -x play-from-disk2; sleep 1'
scp play-from-disk2 zebul@192.168.0.213:tmp/play-from-disk2
ssh zebul@192.168.0.213 'cd tmp; nohup ./play-from-disk2 -signal-addr "ws://<mac-ip>:8080/join?room=default" > pfd2.log 2>&1 < /dev/null &'
ssh zebul@192.168.0.213 'tail -f tmp/pfd2.log'   # expect "camera: 30.0 fps ... 0 dropped" every 10 s

# 3. Viewer: open play-from-disk2/index.html (file://) and click Connect (server localhost:8080)
```

- Kill the old process **before** `scp`. Overwriting a running binary fails with "text file busy" or leaves the old process running.
- Redirect stdin from `/dev/null` and run with `nohup`, otherwise the ssh command hangs or the process dies with the session.
- Binaries (`play-from-disk2`, `signaling-server`) are git-ignored. Do not commit them.
- Healthy Chrome stats (`inbound-rtp`, kind video): `framesDecoded` grows by about 30/s, `keyFramesDecoded` grows by about 1/s, `packetsLost=0`, `pliCount` stays low, `jitterBufferDelay/jitterBufferEmittedCount` is about 20-40 ms, and the video is 638x480 (640 minus the 2 px crop).
- The E2E Playwright scripts used so far lived in `/tmp` and are gone. Recreate them with `npm i playwright` and `chromium.launch({ channel: 'chrome', headless: false })` (uses the installed Google Chrome). In the page, `pc` is a top-level `let`, so `page.evaluate(() => pc.getStats())` works.

## Pitfalls learned the hard way (do not regress)

- `blackjack/webcam`:
  - `ReadFrame()` re-queues the V4L2 buffer **before** you copy it, so the driver can overwrite the frame mid-copy and corrupt the H.264. Always use `GetFrame()`, copy, then `ReleaseFrame()`.
  - The default buffer count is 256 (about 8.5 s of hidden latency at 30 fps). Call `SetBufferCount` before `StartStreaming`.
  - `WaitForFrame(timeout)` takes **seconds**, not milliseconds.
- bcm2835 encoder controls:
  - Use the real IDs: `h264_i_frame_period=0x990a66`, `repeat_sequence_header=0x9909e2`, `force_key_frame=0x9909e5`, `h264_profile=0x990a6b`, `h264_level=0x990a67`, `video_bitrate=0x9909cf`. Older code used a nonexistent "GOP size" ID `0x990904`.
  - Set profile and level before `STREAMON`.
  - Controls persist across opens, so a previous run's settings stay active until changed.
  - Without `repeat_sequence_header=1`, SPS/PPS appear only once at stream start, and viewers joining later can never decode.
  - The driver can deliver SPS/PPS in their own buffer. These must be merged into the next picture rather than sent as a separate sample.
- pion:
  - `TrackLocalStaticSample` advances the RTP timestamp even for samples that produce no packets, such as SPS/PPS-only samples. It also stamps timestamps from `Duration`, which drifts.
  - For both reasons the sender uses `TrackLocalStaticRTP` plus its own `rtp.Packetizer`, with timestamps from capture time.
  - `RegisterDefaultInterceptors` is required for NACK retransmission and RTCP sender reports.
  - RTCP must be read from the `RTPSender` (`ReadRTCP`), both for interceptors and to see PLI/FIR.
- WebRTC flow:
  - A browser that already has a remote description cannot apply a new offer from a restarted sender, so it needs a fresh `RTCPeerConnection`.
  - Do not pre-add `recvonly` transceivers on the answerer. They are not matched to the offer's m-lines.
- Pi camera image: the ISP produces a white last column at every resolution (1-2 px). It is fixed by SPS cropping, not by changing the format. Verify a rewritten stream with `ffprobe -f h264`.
- RP1 performance: keep per-frame work and logging minimal. Before blaming the code for frame-rate drops, check `top`, `pgrep -a strace`, `pgrep -a htop` and `vcgencmd get_throttled` (it was `0x0`; 700 MHz, about 50 C).

## Debugging recipes on RP1

```sh
v4l2-ctl -d /dev/video0 -l                      # encoder/camera controls and current values
v4l2-ctl -d /dev/video0 --list-formats-ext      # formats (H264, YU12, MJPG, ...)
# raw capture without the app (stop play-from-disk2 first: the device is exclusive)
v4l2-ctl -d /dev/video0 --set-fmt-video=width=640,height=480,pixelformat=H264
v4l2-ctl -d /dev/video0 --stream-mmap --stream-count=60 --stream-to=/tmp/cap.h264
# then scp it back and inspect with: ffprobe -f h264 cap.h264 ; ffmpeg -i cap.h264 -f null -
```

ffmpeg/ffprobe are available on the dev Mac and on RP1. `python3` is available on RP1 for quick byte inspection.

## Known open items

- Only one viewer at a time: each `join` replaces the current session. Multi-viewer support would need one session per viewer and per-viewer addressing in signaling-server, which currently broadcasts to the whole room.
- signaling-server does not notify the sender when a viewer leaves. The sender notices through ICE failure after about 30 s, or through the next `join`.
- Chrome still reports a rare short hitch (`freezeCount` about 1 per 1-2 min, about 200 ms) caused by scheduling jitter on the single-core Pi. Video never stalls.
- `receiver-h264.html` registers its video element listeners inside `createPeerConnection`, so they duplicate on every offer (cosmetic log noise only). `index.html` registers them once.
- The README's default `-signal-addr` IP (`.174`) and `~/tmp/run.sh` (`.173`) do not point to the dev Mac. Pass the address explicitly.
- `play-from-disk2/go.mod` declares `go 1.26.1`. The Mac has Homebrew Go (1.27 at the time of writing), and there is no Go on RP1: always cross-compile.
