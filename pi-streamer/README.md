# pi-streamer

Streams live video from Linux V4L2 cameras with a hardware H.264 encoder (for example the Raspberry
Pi camera on `/dev/video0`) to the owner's `pi-viewer` clients (Android, iOS, browser) via WebRTC.
Its role in the system is described in `docs/TECHNICAL_SPECIFICATION.md` (section 3.3).

## How it works

- The machine is paired once with an account (`pi-streamer pair -code XXXX-XXXX`). It stores only
  its own machine credential, exchanges it for a short-lived machine token at `pi-account-server`
  and keeps an outbound WebSocket connection to `pi-signaling-server`.
- It discovers its cameras (V4L2 capture devices with H.264 output), reports them to the account
  server and rescans `/dev/video*` every 10 s.
- A viewer's `stream.start` opens the camera (once per camera, shared by all of its viewers) and
  creates a WebRTC session. Each session has its own bounded queue; a slow viewer drops frames up
  to the next keyframe without affecting the others. The camera is closed after the last session.
- The camera's H.264 output is read directly through V4L2 (no ffmpeg, no re-encoding). The encoder
  is configured for Constrained Baseline level 3.1, a keyframe every second and SPS/PPS repeated on
  every keyframe.
- RTP timestamps come from the frame capture time. Keyframe requests from viewers (PLI/FIR) force
  an encoder keyframe (at most one per second), and lost packets are retransmitted (NACK).
- The streamer is the WebRTC offerer; `pi-viewer` answers. Established sessions keep running when
  the signaling connection drops.
- The Raspberry Pi camera outputs a bright column on the right edge of every frame. `-crop-right`
  (default 2 px) hides it by rewriting the SPS cropping fields, without re-encoding.

## Running

pi-streamer runs on the Pi as a systemd service. Build, test and deploy from the repository root
(the development machine only builds; nothing runs there):

```
./scripts/install-services.sh             # all services
pi-streamer/scripts/install-service.sh    # only the streamer
pi-streamer/scripts/pair.sh XXXX-XXXX RP1 # pair with the account that created the code in pi-viewer
```

Service details: `docs/SERVICE_ARCHITECTURE.md`. Building by hand: `make pi` (ARMv6, every Pi) or
`make pi64` (64-bit OS).

### Command line options

| Flag | Default | Description |
| --- | --- | --- |
| `-account-url` | `http://127.0.0.1:8090` | pi-account-server base URL (the signaling URL and ICE servers come from it) |
| `-state-dir` | `/var/lib/pi-stream` | Directory of the machine credential (`machine.json`) |
| `-max-sessions` | `4` | Concurrent viewer sessions; more are rejected as busy (the installer uses 2 on a Pi 1) |
| `-width`, `-height` | `640`, `480` | Resolution (all cameras) |
| `-fps` | `30` | Frame rate |
| `-bitrate` | `1500000` | Encoder target bitrate (bit/s) |
| `-keyframe-interval` | = fps | Frames between keyframes |
| `-crop-right` | `2` | Pixels cropped from the right edge (0 disables) |
| `-stun` | Google STUN | STUN server used when the account server sends no ICE servers |

`pi-streamer pair` takes `-code` (required), `-name` (default: host name), `-account-url`,
`-state-dir` and `-force` (replace an existing credential).

While a camera is open the streamer logs its statistics every 10 s (fps, bitrate, keyframes, max
frame gap, queue depth, dropped frames, sessions).

## Building and testing

```
make test   # unit tests (run on any OS)
make pi     # linux/arm GOARM=6 binary ./pi-streamer
make pi64   # linux/arm64 binary ./pi-streamer-arm64
```
