# pi-streamer

Streams live video from a Linux V4L2 camera with a hardware H.264 encoder
(for example the Raspberry Pi camera on `/dev/video0`) to browsers via WebRTC.

## How it works

- The camera's H.264 output is read directly through V4L2 (no ffmpeg, no
  re-encoding). The encoder is configured for Constrained Baseline level 3.1,
  a keyframe every second and SPS/PPS repeated on every keyframe.
- The camera is read continuously. Frames go to the connected viewer through
  a bounded queue; if sending falls behind, frames are dropped up to the next
  keyframe so latency stays bounded and decoding never breaks.
- RTP timestamps come from the frame capture time. Keyframe requests from the
  browser (PLI/FIR) force an encoder keyframe, and lost packets are
  retransmitted (NACK).
- The app is the WebRTC offerer. It sends a fresh offer when it connects to
  the signaling server, whenever a viewer joins the room, and after a session
  ends. The browser page (`index.html` or `receiver-h264.html`) answers.
- The Raspberry Pi camera outputs a bright column on the right edge of every
  frame. `-crop-right` (default 2 px) hides it by rewriting the SPS cropping
  fields, without re-encoding.

## Running

1. Start the signaling server on a machine reachable by both the sender and
   the viewer:
   ```
   cd ../pi-signaling-server && make build && ./pi-signaling-server -addr :8080
   ```
2. Build and copy the sender to the Pi (`make pi` for ARMv6, e.g. Pi 1/Zero;
   `make pi64` for 64-bit OS), then run it there:
   ```
   ./pi-streamer -signal-addr "ws://<signaling-host>:8080/join?room=default"
   ```
3. Open `index.html` in a browser, set the server to `<signaling-host>:8080`
   and click Connect. Start order does not matter.
   The Android, iOS and Kotlin/Wasm browser viewer is in `../pi-viewer`
   (see its README). Use one viewer per room at a time.

### Command line options

| Flag | Default | Description |
| --- | --- | --- |
| `-signal-addr` | `ws://192.168.0.174:8080/join?room=default` | Signaling server URL including the room |
| `-video-device` | `/dev/video0` | V4L2 device with H.264 output |
| `-width`, `-height` | `640`, `480` | Resolution |
| `-fps` | `30` | Frame rate |
| `-bitrate` | `1500000` | Encoder target bitrate (bit/s) |
| `-keyframe-interval` | = fps | Frames between keyframes |
| `-crop-right` | `2` | Pixels cropped from the right edge (0 disables) |
| `-stun` | Google STUN | STUN server, empty to disable |

The sender logs camera statistics every 10 s (fps, bitrate, keyframes, max
frame gap, queue depth, dropped frames).

## Building and testing

```
make test   # unit tests (run on any OS)
make pi     # linux/arm GOARM=6 binary ./pi-streamer
make pi64   # linux/arm64 binary ./pi-streamer-arm64
```
