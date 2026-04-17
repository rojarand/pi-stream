# PiStreamer

Lightweight WebRTC video/audio streamer for Raspberry Pi. Captures from camera and microphone, streams to any browser via WebRTC using the companion signaling server.

## Architecture

```
Pi (camera + mic)  ──WebRTC──>  Signaling Server (Go/WS)  <──WebRTC──>  Browser (index.html)
```

- **PiStreamer** (`pi-stream/`): Runs on the Pi. Uses `ffmpeg` for video capture and `arecord` for audio, publishes via WebRTC.
- **Signaling Server** (`signaling-server/`): WebSocket relay that exchanges SDP offers/answers and ICE candidates between peers.
- **Viewer** (`index.html`): Browser-based viewer that connects to the same room and receives the stream.

## Prerequisites on the Pi

```bash
sudo apt install -y ffmpeg alsa-utils
```

Verify devices:

```bash
# List cameras
v4l2-ctl --list-devices

# Test mic
arecord -f S16_LE -r 48000 -c 2 -d 3 test.wav
```

## Build

### Cross-compile from macOS/Linux

```bash
# For Raspberry Pi 3/4 (32-bit ARMv6)
make pi

# For Raspberry Pi 3/4/5 (64-bit)
make pi64

# For Linux x86_64
make x86_64
```

### Build directly on the Pi

```bash
make build
```

## Usage

### 1. Start the signaling server

```bash
cd signaling-server
go run main.go
```

### 2. Serve the viewer HTML

Open `index.html` in a browser (or serve with `python3 -m http.server`).

### 3. Run PiStreamer on the Pi

```bash
# Defaults: ws://localhost:8080, room "default", /dev/video0
./pi-stream

# Custom options
./pi-stream \
  -signaling ws://192.168.1.100:8080 \
  -room living-room \
  -video /dev/video0 \
  -audio default \
  -width 1280 \
  -height 720 \
  -fps 30
```

### 4. Open the viewer

Enter the same room name in the browser viewer and click **Start Sharing**.

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-signaling` | `ws://localhost:8080` | Signaling server WebSocket URL |
| `-room` | `default` | Room name (must match viewer) |
| `-video` | `/dev/video0` | V4L2 video device |
| `-audio` | `default` | ALSA audio device |
| `-width` | `640` | Video width |
| `-height` | `480` | Video height |
| `-fps` | `24` | Frames per second |

## Notes

- **Video**: Uses `ffmpeg` subprocess to capture from V4L2 and encode H.264 Annex B. NAL units are parsed and sent via WebRTC.
- **Audio**: Uses `arecord` subprocess (no cgo/libasound dependency).
- Binary is ~12MB stripped. Just copy and run.
- If no camera or mic is available, it continues without that track.

## Deploy to Pi over SSH

```bash
make install
# Then on the Pi:
./pi-stream
```
