package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v3"
	"github.com/pion/webrtc/v3/pkg/media"
)

const (
	retryDelay = 5 * time.Second
)

// min returns the smaller of two integers
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// SignalMessage represents the signaling message format
type SignalMessage struct {
	Type string      `json:"type"` // "offer", "answer", "candidate"
	Data interface{} `json:"data"`
	Room string      `json:"room,omitempty"`
}

// SignalingClient handles communication with the signaling server
type SignalingClient struct {
	conn   *websocket.Conn
	room   string
	answer chan *webrtc.SessionDescription
	closed int32 // atomic flag to track if connection is closed
	mutex  sync.Mutex // Mutex to protect WebSocket writes
}

// NewSignalingClient creates a new signaling client
func NewSignalingClient(signalingAddr, room string) (*SignalingClient, error) {
	log.Printf("Attempting to connect to signaling server: %s", signalingAddr)
	conn, _, err := websocket.DefaultDialer.Dial(signalingAddr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to signaling server: %w", err)
	}
	log.Printf("Successfully connected to signaling server")

	return &SignalingClient{
		conn:   conn,
		room:   room,
		answer: make(chan *webrtc.SessionDescription, 1),
	}, nil
}

// SendOffer sends the offer to the signaling server
func (s *SignalingClient) SendOffer(desc *webrtc.SessionDescription) error {
	if atomic.LoadInt32(&s.closed) == 1 {
		return fmt.Errorf("signaling connection is closed")
	}
	
	log.Printf("Sending offer to signaling server: Type=%s, SDP Length=%d", desc.Type, len(desc.SDP))
	
	msg := SignalMessage{
		Type: "offer",
		Data: desc,
		Room: s.room,
	}
	
	s.mutex.Lock()
	defer s.mutex.Unlock()
	
	err := s.conn.WriteJSON(msg)
	if err != nil {
		log.Printf("Error sending offer: %v", err)
	}
	return err
}

// Listen waits for messages from the signaling server
func (s *SignalingClient) Listen() {
	defer atomic.StoreInt32(&s.closed, 1)

	log.Println("Started listening for messages from signaling server")

	for {
		var msg SignalMessage
		err := s.conn.ReadJSON(&msg)
		if err != nil {
			log.Printf("Error reading from WebSocket: %v", err)
			close(s.answer)
			return
		}

		log.Printf("Received message from signaling server: Type=%s, Room=%s", msg.Type, msg.Room)

		switch msg.Type {
		case "answer":
			s.handleAnswer(msg)
		case "candidate":
			s.handleCandidate(msg)
		default:
			log.Printf("Unknown message type received: %s", msg.Type)
		}
	}
}

// handleAnswer processes the answer message
func (s *SignalingClient) handleAnswer(msg SignalMessage) {
	descData, ok := msg.Data.(map[string]interface{})
	if !ok {
		log.Printf("Invalid answer format: %v", msg.Data)
		return
	}

	typeDesc, ok := descData["type"].(string)
	if !ok {
		log.Printf("Invalid answer type: %v", descData["type"])
		return
	}

	sdpDesc, ok := descData["sdp"].(string)
	if !ok {
		log.Printf("Invalid answer SDP: %v", descData["sdp"])
		return
	}

	sd := &webrtc.SessionDescription{
		Type: webrtc.NewSDPType(typeDesc),
		SDP:  sdpDesc,
	}

	log.Printf("Parsed answer - Type: %s, SDP Length: %d", sd.Type, len(sd.SDP))
	s.answer <- sd
}

// handleCandidate processes the ICE candidate message
func (s *SignalingClient) handleCandidate(msg SignalMessage) {
	log.Printf("Received ICE candidate: %v", msg.Data)
}

// WaitForAnswer waits for the answer from the signaling server
func (s *SignalingClient) WaitForAnswer(ctx context.Context) (*webrtc.SessionDescription, error) {
	log.Println("Waiting for answer from signaling server...")
	
	select {
	case answer, ok := <-s.answer:
		if !ok {
			return nil, fmt.Errorf("signaling channel closed")
		}
		log.Println("Received answer from signaling server")
		return answer, nil
	case <-ctx.Done():
		log.Println("Timed out waiting for answer")
		return nil, ctx.Err()
	}
}

// SendAnswer sends the answer to the signaling server
func (s *SignalingClient) SendAnswer(desc *webrtc.SessionDescription) error {
	if atomic.LoadInt32(&s.closed) == 1 {
		return fmt.Errorf("signaling connection is closed")
	}
	
	log.Printf("Sending answer to signaling server: Type=%s, SDP Length=%d", desc.Type, len(desc.SDP))
	
	msg := SignalMessage{
		Type: "answer",
		Data: desc,
		Room: s.room,
	}
	
	s.mutex.Lock()
	defer s.mutex.Unlock()
	
	err := s.conn.WriteJSON(msg)
	if err != nil {
		log.Printf("Error sending answer: %v", err)
	}
	return err
}

// Close closes the signaling connection
func (s *SignalingClient) Close() error {
	log.Println("Closing signaling connection")
	atomic.StoreInt32(&s.closed, 1)
	return s.conn.Close()
}

func main() {
	// Define command-line flags
	defaultSignalAddr := "ws://192.168.0.174:8080/join?room=default"
	signalAddr := flag.String("signal-addr", defaultSignalAddr, "Signaling server address")
	videoDevice := flag.String("video-device", "/dev/video0", "Video capture device")
	width := flag.Int("width", 640, "Video width")
	height := flag.Int("height", 480, "Video height")
	fps := flag.Int("fps", 30, "Video FPS")
	flag.Parse()
	
	log.Printf("Starting play-from-disk2 application as a sender with signaling address: %s", *signalAddr)
	
	// Since we're using specific codecs, we need to create a media engine with the right codecs
	mediaEngine := webrtc.MediaEngine{}

	// Register H264 codec with appropriate parameters
	videoRTCPFeedback := []webrtc.RTCPFeedback{
		{Type: "goog-remb", Parameter: ""},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack", Parameter: ""},
		{Type: "nack", Parameter: "pli"},
	}
	
	// Register H264 codec with a more widely supported profile
	if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:     webrtc.MimeTypeH264,
			ClockRate:    90000,
			Channels:     0,
			SDPFmtpLine:  "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
			RTCPFeedback: videoRTCPFeedback,
		},
		PayloadType: 96, // Use dynamic payload type to avoid conflicts
	}, webrtc.RTPCodecTypeVideo); err != nil {
		log.Printf("Error registering H264 codec: %v", err)
	}

	// Register Opus codec
	if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:    webrtc.MimeTypeOpus,
			ClockRate:   48000,
			Channels:    2,
			SDPFmtpLine: "minptime=10;useinbandfec=1",
			RTCPFeedback: nil,
		},
		PayloadType: 111, // Standard Opus payload type
	}, webrtc.RTPCodecTypeAudio); err != nil {
		log.Printf("Error registering Opus codec: %v", err)
	}

	// Create the API with the media engine
	api := webrtc.NewAPI(webrtc.WithMediaEngine(&mediaEngine))

	// Connect to the signaling server once
	var signaler *SignalingClient
	var err error
	
	for {
		// Extract room from signalAddr
		room := "default"
		if idx := strings.LastIndex(*signalAddr, "?room="); idx != -1 {
			room = (*signalAddr)[idx+6:] // 6 is the length of "?room="
		}
		
		signaler, err = NewSignalingClient(*signalAddr, room)
		if err != nil {
			log.Printf("Failed to create signaling client: %v, retrying in %v...", err, retryDelay)
			time.Sleep(retryDelay)
			continue
		}
		break
	}

	// Start listening for messages from signaling server
	go signaler.Listen()

	// Create video capture directly from device
	videoCapture, err := NewVideoCapture(*videoDevice, *width, *height, *fps)
	if err != nil {
		log.Fatalf("Failed to open video device %s: %v", *videoDevice, err)
	}
	defer videoCapture.Close()

	log.Println("Streaming service started, waiting for connections...")

	for {
		log.Println("Creating new WebRTC peer connection to send offers...")
		
		// Create a new RTCPeerConnection
		config := webrtc.Configuration{
			ICEServers: []webrtc.ICEServer{
				{
					URLs: []string{"stun:stun.l.google.com:19302"},
				},
			},
		}

		peerConnection, err := api.NewPeerConnection(config)
		if err != nil {
			log.Printf("Failed to create peer connection: %v", err)
			panic(err)
		}

		// Create track for video
		videoTrack, err := webrtc.NewTrackLocalStaticSample(
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, // Changed from VP8 to H264
			"video", "pion2")
		if err != nil {
			log.Printf("Failed to create video track: %v", err)
			panic(err)
		}

		// Add track to peer connection
		_, err = peerConnection.AddTrack(videoTrack)
		if err != nil {
			log.Printf("Failed to add video track: %v", err)
			panic(err)
		}
		log.Println("Successfully added video track to peer connection")

		// Set the handler for ICE connection state
		peerConnection.OnICEConnectionStateChange(func(connectionState webrtc.ICEConnectionState) {
			log.Printf("ICE Connection State has changed to %s", connectionState.String())
			if connectionState == webrtc.ICEConnectionStateConnected {
				log.Println("✅ Successfully connected to peer!")
			} else if connectionState == webrtc.ICEConnectionStateFailed {
				log.Println("❌ ICE Connection failed")
			} else if connectionState == webrtc.ICEConnectionStateDisconnected {
				log.Println("📡 ICE Connection disconnected")
			} else if connectionState == webrtc.ICEConnectionStateClosed {
				log.Println("🔒 ICE Connection closed")
			}
		})

		// Set the handler for Peer connection state
		peerConnection.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
			log.Printf("Peer Connection State has changed to %s", state.String())
			if state == webrtc.PeerConnectionStateConnected {
				log.Println("🎉 Full WebRTC connection established!")
			} else if state == webrtc.PeerConnectionStateFailed {
				log.Println("💥 Peer connection failed - will wait for new connections")
			} else if state == webrtc.PeerConnectionStateDisconnected {
				log.Println("🚫 Peer connection disconnected - will wait for new connections")
			} else if state == webrtc.PeerConnectionStateClosed {
				log.Println("❌ Peer connection closed - will wait for new connections")
			}
		})

		// Handle incoming ICE candidates
		peerConnection.OnICECandidate(func(candidate *webrtc.ICECandidate) {
			if candidate != nil {
				log.Printf("📨 Sending ICE candidate: %s", candidate.ToJSON().Candidate)

				// Send the candidate via signaling
				msg := SignalMessage{
					Type: "candidate",
					Data: candidate.ToJSON(),
					Room: signaler.room, // Use the actual room instead of hardcoded "default"
				}
				
				signaler.mutex.Lock()
				err := signaler.conn.WriteJSON(msg)
				signaler.mutex.Unlock()
				
				if err != nil {
					log.Printf("Failed to send ICE candidate: %v", err)
				}
			}
		})

		// Create an offer to send to the browser
		log.Println("Creating WebRTC offer...")
		offer, err := peerConnection.CreateOffer(nil)
		if err != nil {
			log.Printf("Failed to create offer: %v", err)
			_ = peerConnection.Close()
			continue
		}

		// Sets the LocalDescription, and starts our UDP listeners
		log.Println("Setting local description...")
		err = peerConnection.SetLocalDescription(offer)
		if err != nil {
			log.Printf("Failed to set local description: %v", err)
			_ = peerConnection.Close()
			continue
		}

		// Send the offer to the signaling server
		log.Println("Sending offer via signaling server...")
		err = signaler.SendOffer(peerConnection.LocalDescription())
		if err != nil {
			log.Printf("Failed to send offer: %v", err)
			_ = peerConnection.Close()
			time.Sleep(retryDelay)
			continue
		}

		// Wait for the answer with timeout
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		
		log.Println("Waiting for answer from remote peer...")
		answer, err := signaler.WaitForAnswer(ctx)
		cancel()
		if err != nil {
			log.Printf("Failed to receive answer: %v", err)
			_ = peerConnection.Close()
			continue
		}

		// Apply the answer as the remote description
		log.Println("Setting remote description...")
		err = peerConnection.SetRemoteDescription(*answer)
		if err != nil {
			log.Printf("Failed to set remote description: %v", err)
			_ = peerConnection.Close()
			continue
		}

		log.Println("Successfully established WebRTC session negotiation!")

		// Start pushing buffers on the video track
		videoRoutineStopped := make(chan bool)
		videoActive := &atomic.Value{}
		videoActive.Store(true)
		
		go func() {
			defer func() { 
				videoActive.Store(false)
				videoRoutineStopped <- true 
				log.Println("Video streaming routine stopped")
			}()
			
			frameCount := 0
			idrFrameFound := false  // Track if we've seen an IDR frame
			firstFrameTime := time.Now()
			
			// Buffer frames until we get the first IDR frame
			var bufferedFrames [][]byte
			bufferingForIDR := true
			
			// Calculate the frame interval based on FPS
			frameInterval := time.Second / time.Duration(*fps)
			lastFrameTime := time.Now()
			
			// Add a timeout for IDR frame - if we don't get one within 3 seconds, start sending frames anyway
			idrTimeout := time.NewTimer(3 * time.Second)
			
			for {
				// Check if the peer connection is still active
				connectionState := peerConnection.ConnectionState()
				if connectionState == webrtc.PeerConnectionStateClosed ||
				   connectionState == webrtc.PeerConnectionStateFailed ||
				   connectionState == webrtc.PeerConnectionStateDisconnected {
					log.Printf("Peer connection closed (%s), stopping video routine", connectionState.String())
					return
				}

				// Capture frame from video device
				frame, err := videoCapture.CaptureFrame()
				if err != nil {
					log.Printf("Error capturing frame: %v", err)
					time.Sleep(frameInterval)
					continue
				}

				if frame != nil {
					frameCount++
					
					// Check for H.264 NAL unit start code (0x00000001)
					if len(frame) >= 5 && 
					   frame[0] == 0x00 && frame[1] == 0x00 && frame[2] == 0x00 && frame[3] == 0x01 {
						nalType := frame[4] & 0x1F
						nalTypeName := ""
						switch nalType {
						case 1:
							nalTypeName = "P-frame"
						case 3:
							nalTypeName = "SPS-subset"
						case 5:
							nalTypeName = "IDR-frame"
						case 7:
							nalTypeName = "SPS"
						case 8:
							nalTypeName = "PPS"
						default:
							nalTypeName = fmt.Sprintf("Other (type %d)", nalType)
						}
						log.Printf("NAL Unit detected: type=%d (%s), size=%d bytes", nalType, nalTypeName, len(frame))
						
						if nalType == 5 { // IDR (Instantaneous Decoder Refresh) frame
							log.Printf("✅ Found IDR (keyframe) at frame %d, elapsed time: %v", 
								frameCount, time.Since(firstFrameTime))
							idrFrameFound = true
							
							// Now that we have an IDR frame, send all buffered frames
							if bufferingForIDR {
								bufferingForIDR = false
								log.Printf("Sending %d buffered frames followed by the first IDR frame", len(bufferedFrames))
								
								// Send all buffered frames with proper timing
								for i, bufferedFrame := range bufferedFrames {
									sample := media.Sample{
										Data:     bufferedFrame,
										Duration: frameInterval, // Use calculated frame interval
									}
									
									if err = videoTrack.WriteSample(sample); err != nil {
										log.Printf("Error writing buffered frame %d: %v", i, err)
										continue
									}
									// Brief pause between sending buffered frames to maintain timing
									time.Sleep(frameInterval / 10)
								}
								bufferedFrames = nil // Clear the buffer
								
								// Now send the IDR frame itself
								sample := media.Sample{
									Data:     frame,
									Duration: frameInterval, // Use calculated frame interval
								}
								
								if err = videoTrack.WriteSample(sample); err != nil {
									log.Printf("Error writing IDR frame: %v", err)
								}
							}
						}
					} else {
						log.Printf("Frame captured without H.264 start code, size: %d bytes, first 10 bytes: %x", len(frame), frame[:min(10, len(frame))])
					}
					
					// Warn if we haven't seen an IDR frame after a reasonable time
					if !idrFrameFound && frameCount > *fps*5 { // 5 seconds at current FPS
						log.Printf("⚠️  Warning: No IDR frame found after %d frames (~%ds). Browser may not decode video.", 
							frameCount, frameCount / *fps)
					}
					
					// Check if we should stop buffering due to timeout
					if bufferingForIDR {
						select {
						case <-idrTimeout.C:
							log.Printf("IDR frame timeout reached (3 seconds). Starting to send frames to prevent indefinite blocking.")
							log.Printf("This may cause initial frames to not display properly until an IDR frame arrives.")
							bufferingForIDR = false
							idrFrameFound = true // Mark as found to avoid repeated warnings
							
							// Send any buffered frames we have
							if len(bufferedFrames) > 0 {
								log.Printf("Sending %d buffered frames as fallback", len(bufferedFrames))
								for i, bufferedFrame := range bufferedFrames {
									sample := media.Sample{
										Data:     bufferedFrame,
										Duration: frameInterval, // Use calculated frame interval
									}
									
									if err = videoTrack.WriteSample(sample); err != nil {
										log.Printf("Error writing buffered frame %d: %v", i, err)
										continue
									}
								}
								bufferedFrames = nil // Clear the buffer
							}
						default:
							// Continue with normal buffering
						}
					}
					
					if bufferingForIDR {
						// Still buffering until we get the first IDR frame
						bufferedFrames = append(bufferedFrames, frame)
						
						// Limit buffer size to prevent memory issues
						if len(bufferedFrames) > *fps*10 { // Keep max 10 seconds of frames
							log.Printf("Buffer limit reached, dropping oldest frames to maintain first IDR frame")
							// Keep only the most recent frames, preserving the first IDR frame if we found one
							bufferedFrames = bufferedFrames[len(bufferedFrames)-*fps*5:]
						}
					} else {
						// We have the IDR frame, so send the current frame directly
						sample := media.Sample{
							Data:     frame,
							Duration: frameInterval, // Use calculated frame interval
						}
						
						if err = videoTrack.WriteSample(sample); err != nil {
							// If writing fails because connection closed, exit routine
							connectionState := peerConnection.ConnectionState()
							if connectionState == webrtc.PeerConnectionStateClosed {
								log.Printf("Peer connection closed (%s), stopping video routine", connectionState.String())
								return
							}
							log.Printf("Error writing video sample: %v", err)
							continue
						}
					}

					// Log progress periodically
					if frameCount%(*fps*2) == 0 { // Every 2 seconds
						log.Printf("Sent %d video frames%s", frameCount, 
							func() string {
								if !idrFrameFound {
									return " (waiting for IDR frame)"
								}
								return ""
							}())
					}
				} else {
					log.Printf("Captured empty frame, frame count: %d", frameCount)
				}

				// Sleep for the remaining time to maintain frame rate
				sleepTime := frameInterval - time.Since(lastFrameTime)
				if sleepTime > 0 {
					time.Sleep(sleepTime)
				} else {
					// If we're behind schedule, warn about it but continue
					log.Printf("Warning: Frame processing took longer than frame interval (%v)", -sleepTime)
				}
				lastFrameTime = time.Now()
			}
		}()

		log.Println("Video streaming routine started, waiting for connection to end...")
		
		// Wait for connection to close or routines to stop
		// Only exit this when the connection truly ends
		for {
			select {
			case <-videoRoutineStopped:
				log.Println("Video routine has stopped")
			}
			
			// Check if the peer connection is still active
			connectionState := peerConnection.ConnectionState()
			if connectionState == webrtc.PeerConnectionStateFailed || 
				connectionState == webrtc.PeerConnectionStateClosed ||
				connectionState == webrtc.PeerConnectionStateDisconnected {
				log.Printf("Peer connection ended with state: %s", connectionState.String())
				break
			}
			
			// Small delay to prevent busy waiting
			time.Sleep(100 * time.Millisecond)
		}
		
		log.Println("WebRTC connection ended, cleaning up and waiting for new connections...")
		_ = peerConnection.Close()
		
		// Brief pause before accepting a new connection
		time.Sleep(1 * time.Second)
	}
}
