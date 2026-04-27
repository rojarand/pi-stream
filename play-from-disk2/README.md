# Play From Disk 2

This application streams video from a Linux camera device (e.g., /dev/video0) to a browser using WebRTC.

## Features

- Captures video from a Linux V4L2 camera device (defaults to /dev/video0)
- Streams video using WebRTC to a browser
- Connects to a shared signaling server 
- Supports configurable video resolution and frame rate
- Works specifically with `index2.html` as the receiver page

## How to Run

### Prerequisites

1. Make sure you have a working V4L2 camera device (e.g., /dev/video0)
2. Install ffmpeg: `sudo apt-get install ffmpeg` (on Debian/Ubuntu) or equivalent for your system
3. Make sure the signaling server is running on 192.168.0.174 (see `../signaling-server/` directory)
4. Works specifically with `index2.html` as the receiver page

### Steps

1. Ensure the signaling server is running:
   ```
   cd ../signaling-server
   go run main.go
   ```

2. Open `index2.html` in your browser and click "Connect"

3. Run this application:
   ```
   make run
   ```

4. The video should now stream from the camera to the browser

### Command Line Options

The application supports various command line options:

- `-signal-addr` - Signaling server address (default "ws://192.168.0.174:8080/join?room=default")
- `-video-device` - Video capture device (default "/dev/video0") 
- `-width` - Video width (default 640)
- `-height` - Video height (default 480)
- `-fps` - Video frames per second (default 30)

Example:
```
./play-from-disk2 -video-device /dev/video1 -width 1280 -height 720 -fps 30
```

## ARM Compilation

To cross-compile for ARM platforms (like Raspberry Pi):

```bash
# For ARMv6 (32-bit)
make pi

# For ARM64 (64-bit)
make pi64

# For x86_64
make x86_64
```

## Notes

- The application acts as the WebRTC offerer (sender)
- The browser page acts as the answerer (receiver)
- Both connect to the same signaling server and room
- Video frames are captured from the camera device and sent via WebRTC
- Audio would be read from `output.ogg` if present
- Default signaling server is now located at ws://192.168.0.174:8080