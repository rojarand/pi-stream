# PiStreamer

Lightweight WebRTC video/audio streamer for Raspberry Pi. Captures from V4L2 camera and ALSA microphone, streams to any browser via WebRTC using the companion signaling server.

## Architecture

```
Pi (camera + mic)  ──WebRTC──>  Signaling Server (Go/WS)  <──WebRTC──>  Browser (index.html)
```

- **PiStreamer** (`pi-stream/`): Runs on the Pi. Captures video via V4L2 and audio via ALSA (`arecord`), publishes via WebRTC.
- **Signaling Server** (`signaling-server/`): WebSocket relay that exchanges SDP offers/answers and ICE candidates between peers.
- **Viewer** (`index.html`): Browser-based viewer that connects to the same room and receives the stream.

## Prerequisites on the Pi

```bash
# Required: ALSA utilities for audio capture
sudo apt install -y alsa-utils

# Verify camera is detected
v4l2-ctl --list-devices

# Verify mic works
arecord -f S16_LE -r 48000 -c 2 -d 3 test.wav
```

## Build

### Cross-compile from macOS/Linux

```bash
# For Raspberry Pi 3/4 (32-bit ARMv7)
make pi

# For Raspberry Pi 3/4/5 (64-bit)
make pi64
```

### Build directly on the Pi

```bash
# Install Go on the Pi first, then:
make build
```

## Usage

### 1. Start the signaling server

```bash
cd signaling-server
go run main.go
# Server starts on :8080
```

### 2. Serve the viewer HTML

```bash
# Any static file server works, e.g.:
python3 -m http.server 8080
# Or open index.html directly in a browser
```

### 3. Run PiStreamer on the Pi

```bash
# Default: connects to ws://localhost:8080, room "default"
sudo ./pi-stream

# Custom options
sudo ./pi-stream \
  -signaling ws://192.168.1.100:8080 \
  -room living-room \
  -video /dev/video0 \
  -audio default \
  -width 1280 \
  -height 720 \
  -fps 30
```

### 4. Open the viewer in a browser

Open `index.html` and set the signaling URL to match your server (edit the `SIGNALING_URL_BASE` constant in the HTML). Enter the same room name and click **Start Sharing** to establish the WebRTC connection.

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

- **Requires `sudo`** on the Pi for V4L2 device access.
- Video pixel format: tries MJPEG first (compressed = less CPU), falls back to YUYV.
- Audio: uses `arecord` subprocess (no cgo/libasound link dependency).
- The binary is statically linked (~10MB stripped) — just copy and run.
- If no camera or mic is available, the streamer continues without that track.

## Deploy to Pi over SSH

```bash
make install
# Then on the Pi:
sudo ~/pi-stream
```
