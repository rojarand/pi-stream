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
| `-video` | `/dev/video0` | V4L2 video device (when videosource=camera) |
| `-videosource` | `camera` | Video source: 'camera' or 'file' |
| `-videofile` | `video.mp4` | Video file to stream (when videosource=file) |
| `-audio` | `default` | ALSA audio device |
| `-width` | `640` | Video width |
| `-height` | `480` | Video height |
| `-fps` | `24` | Frames per second |

## Notes

- **Video**: Uses `ffmpeg` subprocess to capture from V4L2 or video file and encode H.264 Annex B. NAL units are parsed and sent via WebRTC.
- **Audio**: Uses `arecord` subprocess (no cgo/libasound dependency) or extracts audio from video file.
- Binary is ~12MB stripped. Just copy and run.
- If no camera/mic or video file is available, it continues without that track.

## Deploy to Pi over SSH

```bash
make install
# Then on the Pi:
./pi-stream
```
module pi-stream

go 1.26.1

require (
	github.com/gorilla/websocket v1.5.3
	github.com/pion/webrtc/v4 v4.2.11
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/pion/datachannel v1.6.0 // indirect
	github.com/pion/dtls/v3 v3.1.2 // indirect
	github.com/pion/ice/v4 v4.2.2 // indirect
	github.com/pion/interceptor v0.1.44 // indirect
	github.com/pion/logging v0.2.4 // indirect
	github.com/pion/mdns/v2 v2.1.0 // indirect
	github.com/pion/randutil v0.1.0 // indirect
	github.com/pion/rtcp v1.2.16 // indirect
	github.com/pion/rtp v1.10.1 // indirect
	github.com/pion/sctp v1.9.4 // indirect
	github.com/pion/sdp/v3 v3.0.18 // indirect
	github.com/pion/srtp/v3 v3.0.10 // indirect
	github.com/pion/stun/v3 v3.1.1 // indirect
	github.com/pion/transport/v4 v4.0.1 // indirect
	github.com/pion/turn/v4 v4.1.4 // indirect
	github.com/wlynxg/anet v0.0.5 // indirect
	golang.org/x/crypto v0.48.0 // indirect
	golang.org/x/net v0.50.0 // indirect
	golang.org/x/sys v0.41.0 // indirect
	golang.org/x/time v0.10.0 // indirect
)package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	signalingURL := flag.String("signaling", "ws://localhost:8080", "Signaling server base URL")
	room := flag.String("room", "default", "Room name")
	videoDevice := flag.String("video", "/dev/video0", "V4L2 video device")
	audioDevice := flag.String("audio", "default", "ALSA audio device")
	fps := flag.Int("fps", 24, "Video FPS")
	width := flag.Int("width", 640, "Video width")
	height := flag.Int("height", 480, "Video height")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Println("=== PiStreamer ===")
	log.Printf("Signaling: %s | Room: %s", *signalingURL, *room)
	log.Printf("Video: %s %dx%d@%d", *videoDevice, *width, *height, *fps)
	log.Printf("Audio: %s", *audioDevice)

	streamer := NewPiStreamer(*signalingURL, *room, *videoDevice, *audioDevice, *fps, *width, *height)

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("Shutting down...")
		streamer.Stop()
	}()

	if err := streamer.Start(); err != nil {
		log.Fatalf("Fatal: %v", err)
	}
}package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// PiStreamer handles video/audio capture and WebRTC publishing
type PiStreamer struct {
	signalingURL string
	room         string
	videoDevice  string
	audioDevice  string
	fps          int
	width        int
	height       int

	pc          *webrtc.PeerConnection
	signaling   *SignalingClient
	videoTrack  *webrtc.TrackLocalStaticSample
	audioTrack  *webrtc.TrackLocalStaticSample
	videoReader *VideoReader
	audioReader *AudioReader
	running     bool
	wg          sync.WaitGroup
}

// NewPiStreamer creates a new PiStreamer
func NewPiStreamer(signalingURL, room, videoDevice, audioDevice string, fps, width, height int) *PiStreamer {
	return &PiStreamer{
		signalingURL: signalingURL,
		room:         room,
		videoDevice:  videoDevice,
		audioDevice:  audioDevice,
		fps:          fps,
		width:        width,
		height:       height,
	}
}

// Start begins the streaming session
func (p *PiStreamer) Start() error {
	// Connect to signaling server
	var err error
	p.signaling, err = NewSignalingClient(p.signalingURL, p.room)
	if err != nil {
		return fmt.Errorf("signaling: %w", err)
	}

	log.Printf("Connected to signaling: %s (room: %s)", p.signalingURL, p.room)

	// Create WebRTC tracks
	p.videoTrack, err = webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264},
		"video", "camera",
	)
	if err != nil {
		return fmt.Errorf("video track: %w", err)
	}

	p.audioTrack, err = webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus},
		"audio", "microphone",
	)
	if err != nil {
		return fmt.Errorf("audio track: %w", err)
	}

	// Open video capture
	p.videoReader, err = openCamera(p.videoDevice, p.width, p.height, p.fps)
	if err != nil {
		log.Printf("No video: %v (continuing without video)", err)
		p.videoReader = nil
	} else {
		p.running = true // Set before goroutines to avoid race
		p.wg.Add(1)
		go p.startVideoCapture()
	}

	// Open audio capture
	p.audioReader, err = openMic(p.audioDevice)
	if err != nil {
		log.Printf("No audio: %v (continuing without audio)", err)
		p.audioReader = nil
	} else {
		p.running = true
		p.wg.Add(1)
		go p.startAudioCapture()
	}

	if p.videoReader == nil && p.audioReader == nil {
		p.running = true
	}

	// Process signaling messages
	for msg := range p.signaling.msgCh {
		if !p.running {
			break
		}

		switch msg.Type {
		case "join":
			log.Printf("Browser joined room - creating offer")
			if err := p.handleJoin(msg); err != nil {
				log.Printf("Join error: %v", err)
			}
		case "offer":
			log.Printf("Received offer from peer")
			if err := p.handleOffer(msg); err != nil {
				log.Printf("Offer error: %v", err)
			}
		case "answer":
			if err := p.handleAnswer(msg); err != nil {
				log.Printf("Answer error: %v", err)
			}
		case "candidate":
			if err := p.handleCandidate(msg); err != nil {
				log.Printf("Candidate error: %v", err)
			}
		}
	}

	return nil
}

// Stop stops the streaming session.
// Closes underlying resources to unblock goroutines from their syscalls,
// then waits for them to exit cleanly.
func (p *PiStreamer) Stop() {
	if !p.running {
		return
	}
	p.running = false

	// Close resources in reverse order of creation to unblock goroutines:
	// 1. Close WebRTC peer connection first
	if p.pc != nil {
		p.pc.Close()
	}
	// 2. Close websocket → unblocks signaling readLoop
	if p.signaling != nil {
		p.signaling.Close()
	}
	// 3. Kill arecord → unblocks audio read
	if p.audioReader != nil {
		p.audioReader.Close()
	}
	// 4. Kill ffmpeg → unblocks video read
	if p.videoReader != nil {
		p.videoReader.Close()
	}

	// Wait for capture goroutines to exit
	p.wg.Wait()
}

// createPeerConnection creates a new WebRTC peer connection
func (p *PiStreamer) createPeerConnection() error {
	config := webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{
			{URLs: []string{"stun:stun.l.google.com:19302"}},
		},
	}

	pc, err := webrtc.NewPeerConnection(config)
	if err != nil {
		return err
	}

	if _, err := pc.AddTrack(p.videoTrack); err != nil {
		pc.Close()
		return err
	}
	if _, err := pc.AddTrack(p.audioTrack); err != nil {
		pc.Close()
		return err
	}

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || !p.running {
			return
		}
		log.Printf("Sending ICE candidate: %s", c.Typ)
		p.signaling.Send(&SignalMessage{
			Type: "candidate",
			Data: c.ToJSON(),
			Room: p.room,
		})
	})

	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		log.Printf("ICE connection state: %s", state)
	})

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("WebRTC: %s", state)
		if state == webrtc.PeerConnectionStateFailed ||
			state == webrtc.PeerConnectionStateDisconnected {
			p.running = false
		}
	})

	p.pc = pc
	return nil
}

// handleJoin handles when a browser joins the room (we initiate the connection)
func (p *PiStreamer) handleJoin(msg *SignalMessage) error {
	if err := p.createPeerConnection(); err != nil {
		return err
	}

	// Create an offer
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return err
	}

	// Sets the LocalDescription, and starts our UDP listeners
	err = p.pc.SetLocalDescription(offer)
	if err != nil {
		return err
	}

	// Send the offer to the browser
	return p.signaling.Send(&SignalMessage{
		Type: "offer",
		Data: offer,
		Room: p.room,
	})
}

// handleOffer handles an incoming WebRTC offer
func (p *PiStreamer) handleOffer(msg *SignalMessage) error {
	if err := p.createPeerConnection(); err != nil {
		return err
	}

	// Marshal and unmarshal the offer data to handle the interface{} type
	offerData, err := json.Marshal(msg.Data)
	if err != nil {
		return fmt.Errorf("marshal offer data: %w", err)
	}

	log.Printf("Received offer SDP length: %d bytes", len(offerData))

	var offer webrtc.SessionDescription
	if err := json.Unmarshal(offerData, &offer); err != nil {
		return fmt.Errorf("unmarshal SDP: %w", err)
	}

	log.Printf("SDP type=%s, SDP length=%d", offer.Type, len(offer.SDP))

	// Check for ICE credentials in SDP
	if offer.SDP == "" {
		return fmt.Errorf("empty SDP in offer")
	}

	if err := p.pc.SetRemoteDescription(offer); err != nil {
		return fmt.Errorf("SetRemoteDescription: %w", err)
	}

	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		return err
	}

	if err := p.pc.SetLocalDescription(answer); err != nil {
		return err
	}

	return p.signaling.Send(&SignalMessage{
		Type: "answer",
		Data: answer,
		Room: p.room,
	})
}

// handleAnswer handles an incoming WebRTC answer
func (p *PiStreamer) handleAnswer(msg *SignalMessage) error {
	if p.pc == nil {
		return fmt.Errorf("no peer connection")
	}

	answerData, err := json.Marshal(msg.Data)
	if err != nil {
		return err
	}

	var answer webrtc.SessionDescription
	if err := json.Unmarshal(answerData, &answer); err != nil {
		return err
	}

	return p.pc.SetRemoteDescription(answer)
}

// handleCandidate handles an incoming ICE candidate
func (p *PiStreamer) handleCandidate(msg *SignalMessage) error {
	if p.pc == nil {
		return fmt.Errorf("no peer connection")
	}

	candidateData, err := json.Marshal(msg.Data)
	if err != nil {
		return err
	}

	var candidate webrtc.ICECandidateInit
	if err := json.Unmarshal(candidateData, &candidate); err != nil {
		return err
	}

	return p.pc.AddICECandidate(candidate)
}

// startVideoCapture reads H.264 Annex B NAL units from ffmpeg, converts to AVCC, and sends to WebRTC
func (p *PiStreamer) startVideoCapture() {
	defer p.wg.Done()

	reader := bufio.NewReader(p.videoReader)
	var nalBuf []byte
	var frameNALs [][]byte // NALs accumulated for current frame
	var spsNAL []byte      // SPS (NAL type 7) - cached for keyframes
	var ppsNAL []byte      // PPS (NAL type 8) - cached for keyframes
	frameCount := 0
	nalLogCount := 0

	for {
		if !p.running {
			return
		}

		// Read bytes looking for NAL start codes
		b, err := reader.ReadByte()
		if err != nil {
			if err == io.EOF {
				return
			}
			log.Printf("Video read: %v", err)
			return
		}
		nalBuf = append(nalBuf, b)

		// Check for start code: 00 00 00 01 or 00 00 01
		startCodeLen := 0
		if len(nalBuf) >= 4 && nalBuf[len(nalBuf)-4] == 0 && nalBuf[len(nalBuf)-3] == 0 &&
			nalBuf[len(nalBuf)-2] == 0 && nalBuf[len(nalBuf)-1] == 1 {
			startCodeLen = 4
		} else if len(nalBuf) >= 3 && nalBuf[len(nalBuf)-3] == 0 &&
			nalBuf[len(nalBuf)-2] == 0 && nalBuf[len(nalBuf)-1] == 1 {
			startCodeLen = 3
		}

		if startCodeLen == 0 {
			continue
		}

		// Found start code — process the previous NAL unit
		if len(nalBuf) > startCodeLen {
			rawNAL := nalBuf[startCodeLen : len(nalBuf)-startCodeLen]
			if len(rawNAL) > 0 {
				nalType := rawNAL[0] & 0x1F

				// Log first few NAL types for debugging
				if nalLogCount < 20 {
					log.Printf("Video: NAL[%d] type=%d (%s), size=%d", nalLogCount, nalType, nalTypeName(nalType), len(rawNAL))
					nalLogCount++
				}

				// Cache SPS/PPS for inclusion with keyframes
				if nalType == 7 {
					spsNAL = make([]byte, len(rawNAL))
					copy(spsNAL, rawNAL)
					log.Printf("Video: Cached SPS, size=%d", len(spsNAL))
				} else if nalType == 8 {
					ppsNAL = make([]byte, len(rawNAL))
					copy(ppsNAL, rawNAL)
					log.Printf("Video: Cached PPS, size=%d", len(ppsNAL))
				}

				frameNALs = append(frameNALs, rawNAL)

				// IDR (5) or slice (1) means frame is complete
				if nalType == 1 || nalType == 5 {
					frameCount++
					if frameCount <= 10 || frameCount%30 == 0 {
						isKeyframe := nalType == 5
						totalSize := 0
						for _, n := range frameNALs {
							totalSize += len(n)
						}
						log.Printf("Video frame #%d: %d NALs, total=%d bytes, keyframe=%v (type=%d), SPS=%v, PPS=%v",
							frameCount, len(frameNALs), totalSize, isKeyframe, nalType, spsNAL != nil, ppsNAL != nil)
					}

					// Build AVCC sample: prepend SPS/PPS if available, then frame NALs
					var avccSample []byte

					// Always prepend SPS/PPS when available so browser can decode
					if spsNAL != nil {
						avcc := make([]byte, 4+len(spsNAL))
						avcc[0] = byte(len(spsNAL) >> 24)
						avcc[1] = byte(len(spsNAL) >> 16)
						avcc[2] = byte(len(spsNAL) >> 8)
						avcc[3] = byte(len(spsNAL))
						copy(avcc[4:], spsNAL)
						avccSample = append(avccSample, avcc...)
					}
					if ppsNAL != nil {
						avcc := make([]byte, 4+len(ppsNAL))
						avcc[0] = byte(len(ppsNAL) >> 24)
						avcc[1] = byte(len(ppsNAL) >> 16)
						avcc[2] = byte(len(ppsNAL) >> 8)
						avcc[3] = byte(len(ppsNAL))
						copy(avcc[4:], ppsNAL)
						avccSample = append(avccSample, avcc...)
					}

					// Add all frame NALs
					for _, nal := range frameNALs {
						avcc := make([]byte, 4+len(nal))
						avcc[0] = byte(len(nal) >> 24)
						avcc[1] = byte(len(nal) >> 16)
						avcc[2] = byte(len(nal) >> 8)
						avcc[3] = byte(len(nal))
						copy(avcc[4:], nal)
						avccSample = append(avccSample, avcc...)
					}

					if err := p.videoTrack.WriteSample(media.Sample{
						Data:     avccSample,
						Duration: 33 * time.Millisecond,
					}); err != nil {
						log.Printf("Video write: %v", err)
						return
					}

					frameNALs = frameNALs[:0]
				}
			}
		}
		nalBuf = nalBuf[len(nalBuf)-startCodeLen:]

		// Cap buffer size
		if len(nalBuf) > 10*1024*1024 {
			log.Printf("NAL buffer too large, resetting")
			nalBuf = nil
			frameNALs = frameNALs[:0]
		}
	}
}

func nalTypeName(t uint8) string {
	switch t {
	case 1:
		return "slice"
	case 5:
		return "IDR"
	case 6:
		return "SEI"
	case 7:
		return "SPS"
	case 8:
		return "PPS"
	default:
		return fmt.Sprintf("unknown(%d)", t)
	}
}

// startAudioCapture reads PCM audio and sends it to WebRTC
func (p *PiStreamer) startAudioCapture() {
	defer p.wg.Done()
	frameSize := 48000 * 2 * 2 / 50 // 20ms at 48kHz stereo S16
	buf := make([]byte, frameSize)

	for {
		n, err := p.audioReader.Read(buf)
		if err != nil || n == 0 {
			if err == io.EOF {
				return
			}
			return
		}

		if err := p.audioTrack.WriteSample(media.Sample{
			Data:     buf[:n],
			Duration: 20 * time.Millisecond,
		}); err != nil {
			log.Printf("Audio write: %v", err)
			return
		}
	}
}package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
)

// AudioReader captures audio using the arecord command (no cgo needed)
type AudioReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openMic opens an ALSA capture via arecord subprocess
func openMic(device string) (*AudioReader, error) {
	args := []string{
		"-f", "S16_LE",
		"-r", "48000",
		"-c", "2",
		"-t", "raw",
		"-q",
	}
	if device != "" && device != "default" {
		args = append([]string{"-D", device}, args...)
	}

	cmd := exec.Command("arecord", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("arecord: %w (sudo apt install alsa-utils)", err)
	}

	log.Printf("Opened mic: %s via arecord", device)
	return &AudioReader{
		stdout: stdout,
		cmd:    cmd,
	}, nil
}

// Read reads audio data
func (a *AudioReader) Read(p []byte) (int, error) {
	return a.stdout.Read(p)
}

// Close closes the audio capture
func (a *AudioReader) Close() error {
	if a.cmd != nil && a.cmd.Process != nil {
		a.cmd.Process.Kill()
		a.cmd.Wait()
	}
	return nil
}package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)", // Software encoder - reliable browser compatibility
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "ultrafast",
				"-tune", "zerolatency",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
		{
			"h264_v4l2m2m", // Pi 4/5 with Bookworm (V4L2 mem2mem)
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-vf", "format=yuv420p",
				"-c:v", "h264_v4l2m2m",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
	}

	for _, enc := range encoders {
		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available", enc.name)
			continue
		}

		// Brief check of stderr for fatal errors
		checkDone := make(chan struct{})
		var checkOutput string
		go func() {
			buf := make([]byte, 2048)
			n, _ := stderr.Read(buf)
			checkOutput = string(buf[:n])
			close(checkDone)
		}()
		select {
		case <-checkDone:
		case <-time.After(2 * time.Second):
		}

		// Check for fatal errors
		if strings.Contains(checkOutput, "Unknown encoder") ||
			strings.Contains(checkOutput, "Invalid argument") {
			cmd.Process.Kill()
			cmd.Wait()
			log.Printf("Encoder %s failed: %s", enc.name, checkOutput[:min(200, len(checkOutput))])
			continue
		}

		// Log ffmpeg startup
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := stderr.Read(buf)
				if err != nil {
					return
				}
				s := string(buf[:n])
				if !strings.Contains(s, "frame=") {
					log.Printf("ffmpeg: %s", s)
				}
			}
		}()

		log.Printf("Opened camera: %s %dx%d@%d via %s", device, width, height, fps, enc.name)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Read reads a raw YUV420P frame
func (v *VideoReader) Read(p []byte) (int, error) {
	return v.stdout.Read(p)
}

// Close closes the video capture
func (v *VideoReader) Close() error {
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
		v.cmd.Wait()
	}
	return nil
}package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)", // Software encoder - reliable browser compatibility
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "ultrafast",
				"-tune", "zerolatency",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
		{
			"h264_v4l2m2m", // Pi 4/5 with Bookworm (V4L2 mem2mem)
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-vf", "format=yuv420p",
				"-c:v", "h264_v4l2m2m",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
	}

	for _, enc := range encoders {
		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available", enc.name)
			continue
		}

		// Brief check of stderr for fatal errors
		checkDone := make(chan struct{})
		var checkOutput string
		go func() {
			buf := make([]byte, 2048)
			n, _ := stderr.Read(buf)
			checkOutput = string(buf[:n])
			close(checkDone)
		}()
		select {
		case <-checkDone:
		case <-time.After(2 * time.Second):
		}

		// Check for fatal errors
		if strings.Contains(checkOutput, "Unknown encoder") ||
			strings.Contains(checkOutput, "Invalid argument") {
			cmd.Process.Kill()
			cmd.Wait()
			log.Printf("Encoder %s failed: %s", enc.name, checkOutput[:min(200, len(checkOutput))])
			continue
		}

		// Log ffmpeg startup
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := stderr.Read(buf)
				if err != nil {
					return
				}
				s := string(buf[:n])
				if !strings.Contains(s, "frame=") {
					log.Printf("ffmpeg: %s", s)
				}
			}
		}()

		log.Printf("Opened camera: %s %dx%d@%d via %s", device, width, height, fps, enc.name)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Read reads a raw YUV420P frame
func (v *VideoReader) Read(p []byte) (int, error) {
	return v.stdout.Read(p)
}

// Close closes the video capture
func (v *VideoReader) Close() error {
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
		v.cmd.Wait()
	}
	return nil
}package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)", // Software encoder - reliable browser compatibility
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "ultrafast",
				"-tune", "zerolatency",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
		{
			"h264_v4l2m2m", // Pi 4/5 with Bookworm (V4L2 mem2mem)
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-vf", "format=yuv420p",
				"-c:v", "h264_v4l2m2m",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
	}

	for _, enc := range encoders {
		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available", enc.name)
			continue
		}

		// Brief check of stderr for fatal errors
		checkDone := make(chan struct{})
		var checkOutput string
		go func() {
			buf := make([]byte, 2048)
			n, _ := stderr.Read(buf)
			checkOutput = string(buf[:n])
			close(checkDone)
		}()
		select {
		case <-checkDone:
		case <-time.After(2 * time.Second):
		}

		// Check for fatal errors
		if strings.Contains(checkOutput, "Unknown encoder") ||
			strings.Contains(checkOutput, "Invalid argument") {
			cmd.Process.Kill()
			cmd.Wait()
			log.Printf("Encoder %s failed: %s", enc.name, checkOutput[:min(200, len(checkOutput))])
			continue
		}

		// Log ffmpeg startup
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := stderr.Read(buf)
				if err != nil {
					return
				}
				s := string(buf[:n])
				if !strings.Contains(s, "frame=") {
					log.Printf("ffmpeg: %s", s)
				}
			}
		}()

		log.Printf("Opened camera: %s %dx%d@%d via %s", device, width, height, fps, enc.name)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Read reads a raw YUV420P frame
func (v *VideoReader) Read(p []byte) (int, error) {
	return v.stdout.Read(p)
}

// Close closes the video capture
func (v *VideoReader) Close() error {
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
		v.cmd.Wait()
	}
	return nil
}package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)", // Software encoder - reliable browser compatibility
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "ultrafast",
				"-tune", "zerolatency",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
		{
			"h264_v4l2m2m", // Pi 4/5 with Bookworm (V4L2 mem2mem)
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-vf", "format=yuv420p",
				"-c:v", "h264_v4l2m2m",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
	}

	for _, enc := range encoders {
		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available", enc.name)
			continue
		}

		// Brief check of stderr for fatal errors
		checkDone := make(chan struct{})
		var checkOutput string
		go func() {
			buf := make([]byte, 2048)
			n, _ := stderr.Read(buf)
			checkOutput = string(buf[:n])
			close(checkDone)
		}()
		select {
		case <-checkDone:
		case <-time.After(2 * time.Second):
		}

		// Check for fatal errors
		if strings.Contains(checkOutput, "Unknown encoder") ||
			strings.Contains(checkOutput, "Invalid argument") {
			cmd.Process.Kill()
			cmd.Wait()
			log.Printf("Encoder %s failed: %s", enc.name, checkOutput[:min(200, len(checkOutput))])
			continue
		}

		// Log ffmpeg startup
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := stderr.Read(buf)
				if err != nil {
					return
				}
				s := string(buf[:n])
				if !strings.Contains(s, "frame=") {
					log.Printf("ffmpeg: %s", s)
				}
			}
		}()

		log.Printf("Opened camera: %s %dx%d@%d via %s", device, width, height, fps, enc.name)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Read reads a raw YUV420P frame
func (v *VideoReader) Read(p []byte) (int, error) {
	return v.stdout.Read(p)
}

// Close closes the video capture
func (v *VideoReader) Close() error {
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
		v.cmd.Wait()
	}
	return nil
}package main

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/gorilla/websocket"
)

// SignalMessage matches the signaling server protocol
type SignalMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	Room string `json:"room,omitempty"`
}

// SignalingClient handles WebSocket connection to the signaling server
type SignalingClient struct {
	conn  *websocket.Conn
	room  string
	msgCh chan *SignalMessage
	done  chan struct{}
}

// NewSignalingClient creates a new signaling client
func NewSignalingClient(signalingURL, room string) (*SignalingClient, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}

	url := signalingURL + "/join?room=" + room
	conn, _, err := dialer.Dial(url, http.Header{})
	if err != nil {
		return nil, err
	}

	sc := &SignalingClient{
		conn:  conn,
		room:  room,
		msgCh: make(chan *SignalMessage, 32),
		done:  make(chan struct{}),
	}

	go sc.readLoop()
	return sc, nil
}

// readLoop reads messages from the WebSocket connection
func (sc *SignalingClient) readLoop() {
	defer close(sc.msgCh)
	for {
		_, data, err := sc.conn.ReadMessage()
		if err != nil {
			log.Printf("Signaling read error: %v", err)
			return
		}

		var msg SignalMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			log.Printf("JSON unmarshal error: %v", err)
			continue
		}

		select {
		case sc.msgCh <- &msg:
		case <-sc.done:
			return
		}
	}
}

// Send sends a signaling message
func (sc *SignalingClient) Send(msg *SignalMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return sc.conn.WriteMessage(websocket.TextMessage, data)
}

// Close closes the signaling client
func (sc *SignalingClient) Close() error {
	close(sc.done)
	return sc.conn.Close()
}