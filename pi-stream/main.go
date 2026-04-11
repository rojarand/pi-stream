package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// SignalMessage matches the signaling server protocol
type SignalMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	Room string `json:"room,omitempty"`
}

// ─── WebSocket Client ────────────────────────────────────────────────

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
		return nil, fmt.Errorf("failed to connect to signaling server: %w", err)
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

// ─── V4L2 Video Capture ─────────────────────────────────────────────

// V4L2Reader reads raw frames from a V4L2 device.
// Uses read() mode which works with most UVC USB cameras.
type V4L2Reader struct {
	fd     int
	width  int
	height int
	fps    int
	pixFmt uint32
}

// openV4L2Camera opens a V4L2 device and configures it for capture.
func openV4L2Camera(device string, width, height, fps int) (*V4L2Reader, error) {
	fd, err := syscall.Open(device, syscall.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", device, err)
	}

	r := &V4L2Reader{
		fd:     fd,
		width:  width,
		height: height,
		fps:    fps,
	}

	if err := r.configure(); err != nil {
		syscall.Close(fd)
		return nil, err
	}

	log.Printf("Opened V4L2: %s %dx%d@%d (%s)", device, width, height, fps, formatName(r.pixFmt))
	return r, nil
}

// V4L2 ioctl constants
// Struct sizes on 32-bit ARM Linux: capability=104, format=204, streamparm=48
const (
	vidiocQuerycap  = 0x80685600
	vidiocGFmt      = 0xc0cc5604
	vidiocSFmt      = 0xc0cc5605
	vidiocGParm     = 0xc06c5615
	vidiocSParm     = 0xc06c5616
	vidiocStreamon  = 0x40045612
	vidiocStreamoff = 0x40045613

	v4l2BufTypeVideoCapture = 1
	v4l2PixFmtMjpeg         = 0x4745504a
	v4l2PixFmtYuyv          = 0x56595559
	v4l2PixFmtH264          = 0x34363248
	v4l2CapVideoCapture     = 0x00000001

	// Exact sizes expected by kernel on 32-bit systems
	v4l2CapabilitySize = 104
	v4l2FormatSize     = 204
	v4l2StreamparmSize = 48

	// Offsets into v4l2_pix_format (within v4l2_format at offset 4)
	offWidth       = 4 + 0
	offHeight      = 4 + 4
	offPixelformat = 4 + 8
	offField       = 4 + 12
)

func (r *V4L2Reader) configure() error {
	// Check capabilities
	var caps [v4l2CapabilitySize]byte
	if err := ioctl(r.fd, vidiocQuerycap, uintptr(unsafe.Pointer(&caps[0]))); err != nil {
		return fmt.Errorf("QUERYCAP: %w", err)
	}
	caps_flags := readU32(caps[:], 24)
	if caps_flags&v4l2CapVideoCapture == 0 {
		return fmt.Errorf("device does not support video capture")
	}

	// Set format: try MJPEG first (compressed = less CPU on Pi), then YUYV
	pixFormats := []uint32{v4l2PixFmtMjpeg, v4l2PixFmtYuyv, v4l2PixFmtH264}
	for _, pf := range pixFormats {
		if r.tryFormat(pf) == nil {
			r.pixFmt = pf
			break
		}
	}

	if r.pixFmt == 0 {
		return fmt.Errorf("no supported pixel format")
	}

	// Set frame rate
	var parm [v4l2StreamparmSize]byte
	writeU32(parm[:], 0, 1)             // timeperframe.numerator = 1
	writeU32(parm[:], 4, uint32(r.fps)) // timeperframe.denominator
	_ = ioctl(r.fd, vidiocSParm, uintptr(unsafe.Pointer(&parm[0])))

	// Start streaming
	bufType := uint32(v4l2BufTypeVideoCapture)
	_ = ioctl(r.fd, vidiocStreamon, uintptr(unsafe.Pointer(&bufType)))

	return nil
}

func (r *V4L2Reader) tryFormat(pixFmt uint32) error {
	var buf [v4l2FormatSize]byte
	writeU32(buf[:], 0, v4l2BufTypeVideoCapture) // type
	writeU32(buf[:], offWidth, uint32(r.width))
	writeU32(buf[:], offHeight, uint32(r.height))
	writeU32(buf[:], offPixelformat, pixFmt)
	writeU32(buf[:], offField, 1) // V4L2_FIELD_NONE

	if err := ioctl(r.fd, vidiocSFmt, uintptr(unsafe.Pointer(&buf[0]))); err != nil {
		return err
	}

	// Verify driver accepted the format
	var check [v4l2FormatSize]byte
	writeU32(check[:], 0, v4l2BufTypeVideoCapture)
	if err := ioctl(r.fd, vidiocGFmt, uintptr(unsafe.Pointer(&check[0]))); err != nil {
		return err
	}
	if readU32(check[:], offPixelformat) != pixFmt {
		return fmt.Errorf("driver rejected format %s", formatName(pixFmt))
	}
	return nil
}

func formatName(pf uint32) string {
	switch pf {
	case v4l2PixFmtMjpeg:
		return "MJPEG"
	case v4l2PixFmtYuyv:
		return "YUYV"
	case v4l2PixFmtH264:
		return "H264"
	default:
		return fmt.Sprintf("0x%08x", pf)
	}
}

func readU32(b []byte, off int) uint32 {
	return uint32(b[off]) | uint32(b[off+1])<<8 | uint32(b[off+2])<<16 | uint32(b[off+3])<<24
}

func writeU32(b []byte, off int, v uint32) {
	b[off] = byte(v)
	b[off+1] = byte(v >> 8)
	b[off+2] = byte(v >> 16)
	b[off+3] = byte(v >> 24)
}

func ioctl(fd int, req uintptr, arg uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, arg)
	if errno != 0 {
		return errno
	}
	return nil
}

// Read reads a frame from the camera
func (r *V4L2Reader) Read(p []byte) (int, error) {
	n, err := syscall.Read(r.fd, p)
	if err != nil {
		if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
			return 0, nil
		}
		return n, err
	}
	return n, err
}

// Close closes the device
func (r *V4L2Reader) Close() error {
	bufType := uint32(v4l2BufTypeVideoCapture)
	_ = ioctl(r.fd, vidiocStreamoff, uintptr(unsafe.Pointer(&bufType)))
	return syscall.Close(r.fd)
}

// ─── Audio Capture (ALSA via arecord) ───────────────────────────────

// ALSAReader captures audio using the arecord command (no cgo needed)
type ALSAReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openALSAMic opens an ALSA capture via arecord subprocess
func openALSAMic(device string) (*ALSAReader, error) {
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

	log.Printf("Opened ALSA mic: %s", device)
	return &ALSAReader{
		stdout: stdout,
		cmd:    cmd,
	}, nil
}

// Read reads audio data
func (a *ALSAReader) Read(p []byte) (int, error) {
	return a.stdout.Read(p)
}

// Close closes the audio capture
func (a *ALSAReader) Close() error {
	if a.cmd != nil && a.cmd.Process != nil {
		a.cmd.Process.Kill()
		a.cmd.Wait()
	}
	return nil
}

// ─── PiStreamer ──────────────────────────────────────────────────────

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
	videoReader *V4L2Reader
	audioReader *ALSAReader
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
	defer p.signaling.Close()

	log.Printf("Connected to signaling: %s (room: %s)", p.signalingURL, p.room)

	// Create WebRTC tracks
	p.videoTrack, err = webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8},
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
	p.videoReader, err = openV4L2Camera(p.videoDevice, p.width, p.height, p.fps)
	if err != nil {
		log.Printf("No video: %v (continuing without video)", err)
		p.videoReader = nil
	} else {
		p.wg.Add(1)
		go p.startVideoCapture()
	}

	// Open audio capture
	p.audioReader, err = openALSAMic(p.audioDevice)
	if err != nil {
		log.Printf("No audio: %v (continuing without audio)", err)
		p.audioReader = nil
	} else {
		p.wg.Add(1)
		go p.startAudioCapture()
	}

	p.running = true

	// Process signaling messages
	for msg := range p.signaling.msgCh {
		if !p.running {
			break
		}

		switch msg.Type {
		case "offer":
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
	// 4. Close video fd → unblocks video read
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
		p.signaling.Send(&SignalMessage{
			Type: "candidate",
			Data: c.ToJSON(),
			Room: p.room,
		})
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

// handleOffer handles an incoming WebRTC offer
func (p *PiStreamer) handleOffer(msg *SignalMessage) error {
	if err := p.createPeerConnection(); err != nil {
		return err
	}

	offerData, err := json.Marshal(msg.Data)
	if err != nil {
		return err
	}

	var offer webrtc.SessionDescription
	if err := json.Unmarshal(offerData, &offer); err != nil {
		return err
	}

	if err := p.pc.SetRemoteDescription(offer); err != nil {
		return err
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

// startVideoCapture starts the video capture loop
func (p *PiStreamer) startVideoCapture(reader *V4L2Reader) {
	frameInterval := time.Second / time.Duration(p.fps)
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()

	buf := make([]byte, p.width*p.height*3) // generous buffer

	for {
		select {
		case <-ticker.C:
			if !p.running {
				return
			}
			n, err := reader.Read(buf)
			if err != nil {
				log.Printf("Video read: %v", err)
				return
			}
			if n == 0 {
				continue
			}

			if err := p.videoTrack.WriteSample(media.Sample{
				Data:     buf[:n],
				Duration: frameInterval,
			}); err != nil {
				log.Printf("Video write: %v", err)
				return
			}
		case <-p.stopCh:
			return
		}
	}
}

// startAudioCapture starts the audio capture loop
func (p *PiStreamer) startAudioCapture(reader *ALSAReader) {
	frameSize := 48000 * 2 * 2 / 50 // 20ms at 48kHz stereo S16
	buf := make([]byte, frameSize)

	for {
		n, err := reader.Read(buf)
		if err != nil || n == 0 {
			if err == io.EOF {
				return
			}
			log.Printf("Audio read: %v", err)
			return
		}

		if err := p.audioTrack.WriteSample(media.Sample{
			Data:     buf[:n],
			Duration: 20 * time.Millisecond,
		}); err != nil {
			log.Printf("Audio write: %v", err)
			return
		}

		select {
		case <-p.stopCh:
			return
		default:
		}
	}
}

// ─── Main ────────────────────────────────────────────────────────────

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
}
