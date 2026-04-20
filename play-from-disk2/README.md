# Play From Disk 2

This application streams video from a local IVF file to a browser using WebRTC.

## Features

- Reads video from a local IVF file (`output.ivf`)
- Streams video using WebRTC to a browser
- Connects to a shared signaling server at 192.168.0.174
- Uses the "default" room for connections
- Works specifically with `index2.html` as the receiver page

## How to Run

### Prerequisites

1. Make sure you have a video file named `output.ivf` in the current directory
2. Make sure the signaling server is running on 192.168.0.174 (see `../signaling-server/` directory)
3. Make sure the video file is in VP8 format and properly encoded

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

4. The video should now stream from the application to the browser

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
- Video frames are read from `output.ivf` and sent via WebRTC
- Audio would be read from `output.ogg` if present
- Default signaling server is now located at ws://192.168.0.174:8080