// pi-streamer streams hardware-encoded H.264 from a V4L2 camera (for
// example the Raspberry Pi camera on /dev/video0) to a browser via WebRTC.
// It is the offerer; the browser page (index.html) answers. Both meet in a
// room on pi-signaling-server.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v3"
)

const (
	retryDelay    = 3 * time.Second
	statsInterval = 10 * time.Second
)

func main() {
	signalAddr := flag.String("signal-addr", "ws://127.0.0.1:8080/join?room=default", "Signaling server WebSocket URL (must include ?room=...)")
	videoDevice := flag.String("video-device", "/dev/video0", "V4L2 capture device with H.264 output")
	width := flag.Int("width", 640, "Video width")
	height := flag.Int("height", 480, "Video height")
	fps := flag.Int("fps", 30, "Video frames per second")
	bitrate := flag.Int("bitrate", 1_500_000, "H.264 target bitrate in bits per second")
	keyInterval := flag.Int("keyframe-interval", 0, "Frames between keyframes (default: one per second)")
	cropRight := flag.Int("crop-right", 2, "Pixels to crop from the right edge (hides the bright edge column of the Raspberry Pi camera; 0 to disable)")
	stunURL := flag.String("stun", "stun:stun.l.google.com:19302", "STUN server URL (empty to disable)")
	flag.Parse()

	if *keyInterval <= 0 {
		*keyInterval = *fps
	}
	room := "default"
	if u, err := url.Parse(*signalAddr); err == nil && u.Query().Get("room") != "" {
		room = u.Query().Get("room")
	}

	api, err := newAPI()
	if err != nil {
		log.Fatalf("Failed to create WebRTC API: %v", err)
	}
	var iceServers []webrtc.ICEServer
	if *stunURL != "" {
		iceServers = []webrtc.ICEServer{{URLs: []string{*stunURL}}}
	}

	var current atomic.Pointer[Session]
	var capture *VideoCapture
	var queue chan Frame
	startCapture := func() error {
		if capture != nil {
			return nil
		}
		var err error
		capture, err = NewVideoCapture(CaptureConfig{Device: *videoDevice, Width: *width, Height: *height, FPS: *fps, Bitrate: *bitrate, KeyInterval: *keyInterval, CropRight: *cropRight})
		if err != nil {
			return err
		}
		queue = make(chan Frame, *fps)
		go func(c *VideoCapture, q chan Frame) {
			for f := range q {
				if s := current.Load(); s != nil {
					s.WriteFrame(f)
				}
			}
			_ = c.Close()
		}(capture, queue)
		go func(c *VideoCapture, q chan Frame) {
			var frames, keyFrames, dropped, bytes, maxQueued int
			var maxGap time.Duration
			var lastCaptured time.Time
			skipToKeyFrame := false
			lastStats := time.Now()
			err := c.Run(func(f Frame) {
				frames++
				if !lastCaptured.IsZero() {
					maxGap = max(maxGap, f.Captured.Sub(lastCaptured))
				}
				lastCaptured = f.Captured
				maxQueued = max(maxQueued, len(q))
				bytes += len(f.Data)
				if f.IsKeyFrame {
					keyFrames++
				}
				if skipToKeyFrame && !f.IsKeyFrame {
					dropped++
				} else {
					select {
					case q <- f:
						skipToKeyFrame = false
					default:
						dropped++
						skipToKeyFrame = true
						c.RequestKeyFrame()
					}
				}
				if d := time.Since(lastStats); d >= statsInterval {
					log.Printf("camera: %.1f fps, %d kbps, %d keyframes, max frame gap %s, max queued %d, %d dropped (sender behind) in last %s", float64(frames)/d.Seconds(), int(float64(bytes)*8/d.Seconds()/1000), keyFrames, maxGap.Round(time.Millisecond), maxQueued, dropped, d.Round(time.Second))
					frames, keyFrames, dropped, bytes, maxQueued, maxGap, lastStats = 0, 0, 0, 0, 0, 0, time.Now()
				}
			})
			if err != nil {
				log.Printf("Video capture stopped: %v", err)
			}
			close(q)
		}(capture, queue)
		return nil
	}
	stopCapture := func() {
		if capture != nil {
			_ = capture.Close()
			capture = nil
			queue = nil
			current.Store(nil)
		}
	}

	sessionID := 0
	for {
		sig, err := DialSignaling(*signalAddr, room)
		if err != nil {
			log.Printf("Signaling server %s unreachable (%v), retrying in %s", *signalAddr, err, retryDelay)
			time.Sleep(retryDelay)
			continue
		}
		log.Printf("Connected to signaling server %s (room %q)", *signalAddr, room)

		var session *Session
		startSession := func(reason string) {
			if err := startCapture(); err != nil {
				log.Printf("failed to start camera: %v", err)
				return
			}
			if session != nil {
				session.Close()
			}
			sessionID++
			log.Printf("[session %d] starting (%s)", sessionID, reason)
			s, err := NewSession(sessionID, api, iceServers, capture, sig)
			if err != nil {
				log.Printf("[session %d] failed to start: %v", sessionID, err)
				session = nil
				current.Store(nil)
				return
			}
			session = s
			current.Store(s)
		}

		// The camera remains stopped until the signaling server tells us that a viewer joined.

	loop:
		for {
			var sessionDone <-chan struct{}
			if session != nil {
				sessionDone = session.Done()
			}
			select {
			case msg, ok := <-sig.Messages:
				if !ok {
					break loop
				}
				handleSignal(msg, session, startSession)
			case <-sessionDone:
				log.Printf("[session %d] ended, stopping camera", session.id)
				current.Store(nil)
				session = nil
				stopCapture()
			}
		}

		if session != nil {
			session.Close()
		}
		stopCapture()
		current.Store(nil)
		_ = sig.Close()
		time.Sleep(retryDelay)
	}
}

func handleSignal(msg SignalMessage, session *Session, startSession func(string)) {
	switch msg.Type {
	case "join":
		// A viewer (re)joined the room: give it a fresh offer.
		startSession("viewer joined")
	case "answer":
		if session == nil {
			return
		}
		var answer webrtc.SessionDescription
		if err := json.Unmarshal(msg.Data, &answer); err != nil {
			log.Printf("Invalid answer: %v", err)
			return
		}
		if err := session.SetAnswer(answer); err != nil {
			log.Printf("[session %d] set answer: %v", session.id, err)
		}
	case "candidate":
		if session == nil {
			return
		}
		var c webrtc.ICECandidateInit
		if err := json.Unmarshal(msg.Data, &c); err != nil {
			log.Printf("Invalid candidate: %v", err)
			return
		}
		if err := session.AddCandidate(c); err != nil {
			log.Printf("[session %d] add candidate: %v", session.id, err)
		}
	case "leave":
		if session != nil {
			log.Printf("[session %d] viewer left", session.id)
			session.Close()
		}
	case "offer":
		// Another sender in the same room; ignore.
	default:
		log.Printf("Ignoring signaling message of type %q", msg.Type)
	}
}

// newAPI builds a WebRTC API that only negotiates H.264 Constrained Baseline,
// with the default interceptors (NACK retransmission, RTCP sender reports).
func newAPI() (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: h264Capability,
		PayloadType:        102,
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	registry := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(m, registry); err != nil {
		return nil, err
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(registry)), nil
}
