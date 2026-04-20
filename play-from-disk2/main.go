package main

import (
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v3"
	"github.com/pion/webrtc/v3/pkg/media"
)

const (
	videoFileName   = "output.ivf" // Default video file to stream
	audioFileName   = "output.ogg" // Default audio file to stream
	retryDelay      = 5 * time.Second
)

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
			log.Println("Processing answer message")
			// The answer comes as a full SessionDescription object
			descData, ok := msg.Data.(map[string]interface{})
			if !ok {
				log.Printf("Invalid answer format: %v", msg.Data)
				continue
			}
			
			// Convert the data to a SessionDescription
			typeDesc, ok := descData["type"].(string)
			if !ok {
				log.Printf("Invalid answer type: %v", descData["type"])
				continue
			}
			
			sdpDesc, ok := descData["sdp"].(string)
			if !ok {
				log.Printf("Invalid answer SDP: %v", descData["sdp"])
				continue
			}
			
			sd := &webrtc.SessionDescription{
				Type: webrtc.NewSDPType(typeDesc),
				SDP:  sdpDesc,
			}
			
			log.Printf("Parsed answer - Type: %s, SDP Length: %d", sd.Type, len(sd.SDP))
			s.answer <- sd
		case "candidate":
			log.Printf("Received ICE candidate: %v", msg.Data)
		}
	}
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
	flag.Parse()
	
	log.Printf("Starting play-from-disk2 application as a sender with signaling address: %s", *signalAddr)
	
	// Since we're using specific codecs, we need to create a media engine with the right codecs
	mediaEngine := webrtc.MediaEngine{}

	// First, register the default codecs
	if err := mediaEngine.RegisterDefaultCodecs(); err != nil {
		log.Printf("Warning: could not register default codecs: %v", err)
	}
	
	// Then register VP8 with specific parameters
	videoRTCPFeedback := []webrtc.RTCPFeedback{
		{Type: "goog-remb", Parameter: ""},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack", Parameter: ""},
		{Type: "nack", Parameter: "pli"},
	}
	
	if err := mediaEngine.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:     webrtc.MimeTypeVP8,
			ClockRate:    90000,
			Channels:     0,
			SDPFmtpLine:  "",
			RTCPFeedback: videoRTCPFeedback,
		},
		PayloadType: 96, // Dynamic payload type
	}, webrtc.RTPCodecTypeVideo); err != nil {
		log.Printf("Error registering VP8 codec: %v", err)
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

	// Open the video file
	videoFile, err := os.Open(videoFileName)
	if err != nil {
		panic(fmt.Sprintf("Failed to open video file %s: %v", videoFileName, err))
	}
	defer videoFile.Close()

	// Read and skip the IVF header
	ivfHeader := make([]byte, 32) // IVF header is 32 bytes
	_, err = videoFile.Read(ivfHeader)
	if err != nil {
		panic(fmt.Sprintf("Failed to read IVF header: %v", err))
	}
	log.Printf("Successfully read IVF header from video file")

	// Open the audio file if it exists
	var audioFile *os.File
	if _, err := os.Stat(audioFileName); err == nil {
		audioFile, err = os.Open(audioFileName)
		if err != nil {
			panic(fmt.Sprintf("Failed to open audio file %s: %v", audioFileName, err))
		}
		defer audioFile.Close()
		
		// Skip OGG header if present
		oggHeader := make([]byte, 32) // Skip OGG header
		audioFile.Read(oggHeader)
		log.Printf("Successfully opened audio file")
	} else {
		log.Printf("Audio file %s not found, will stream video only", audioFileName)
	}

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
			webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8},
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

		// Create track for audio if file exists
		var audioTrack *webrtc.TrackLocalStaticSample
		if audioFile != nil {
			audioTrack, err = webrtc.NewTrackLocalStaticSample(
				webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus},
				"audio", "pion1")
			if err != nil {
				log.Printf("Failed to create audio track: %v", err)
				panic(err)
			}

			_, err = peerConnection.AddTrack(audioTrack)
			if err != nil {
				log.Printf("Failed to add audio track: %v", err)
				panic(err)
			}
			log.Println("Successfully added audio track to peer connection")
		} else {
			log.Printf("Audio file %s not found, streaming video only", audioFileName)
		}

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
				if err := signaler.conn.WriteJSON(msg); err != nil {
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
			
			// Save current position to reset file for each new connection
			initialPos, _ := videoFile.Seek(0, 1) // Get current position
			defer videoFile.Seek(initialPos, 0)   // Reset to initial position when done
			
			frameCount := 0
			for {
				// Check if the peer connection is still active
				connectionState := peerConnection.ConnectionState()
				if connectionState == webrtc.PeerConnectionStateClosed ||
				   connectionState == webrtc.PeerConnectionStateFailed ||
				   connectionState == webrtc.PeerConnectionStateDisconnected {
					log.Printf("Peer connection closed (%s), stopping video routine", connectionState.String())
					return
				}

				// Read IVF frame header (12 bytes)
				frameHeader := make([]byte, 12)
				_, err := io.ReadFull(videoFile, frameHeader)
				if err != nil {
					if err == io.EOF {
						// Loop back to beginning of file after skipping IVF header (32 bytes)
						log.Println("Reached end of video file, looping back to beginning...")
						videoFile.Seek(32, 0)
						continue
					}
					log.Printf("Error reading video frame header: %v", err)
					continue
				}

				// Extract frame size
				frameSize := binary.LittleEndian.Uint32(frameHeader[:4])
				
				// Read the frame data
				frameData := make([]byte, frameSize)
				_, err = io.ReadFull(videoFile, frameData)
				if err != nil {
					log.Printf("Error reading video frame: %v", err)
					continue
				}

				// Send the VP8 frame
				if err = videoTrack.WriteSample(media.Sample{Data: frameData, Duration: time.Second / 30}); err != nil {
					// If writing fails because connection closed, exit routine
					connectionState := peerConnection.ConnectionState()
					if connectionState == webrtc.PeerConnectionStateClosed {
						log.Printf("Peer connection closed (%s), stopping video routine", connectionState.String())
						return
					}
					log.Printf("Error writing video sample: %v", err)
					continue
				}
				
				frameCount++
				if frameCount%30 == 0 { // Log every 30 frames
					log.Printf("Sent %d video frames", frameCount)
				}

				// Sleep to maintain 30fps timing
				time.Sleep(time.Second / 30)
			}
		}()

		// Start pushing buffers on the audio track if present
		audioRoutineStopped := make(chan bool)
		if audioTrack != nil {
			audioActive := &atomic.Value{}
			audioActive.Store(true)
			
			go func() {
				defer func() { 
					audioActive.Store(false)
					audioRoutineStopped <- true 
					log.Println("Audio streaming routine stopped")
				}()
				
				// Save current position to reset file for each new connection
				initialPos, _ := audioFile.Seek(0, 1) // Get current position
				defer audioFile.Seek(initialPos, 0)   // Reset to initial position when done
				
				packetCount := 0
				for {
					// Check if the peer connection is still active
					connectionState := peerConnection.ConnectionState()
					if connectionState == webrtc.PeerConnectionStateClosed ||
					   connectionState == webrtc.PeerConnectionStateFailed ||
					   connectionState == webrtc.PeerConnectionStateDisconnected {
						log.Printf("Peer connection closed (%s), stopping audio routine", connectionState.String())
						return
					}

					// Read audio frames from file
					audioFrame, err := nextAudioFrame(audioFile)
					if err != nil {
						if err == io.EOF {
							// Loop back to beginning of file, skip header again
							log.Println("Reached end of audio file, looping back...")
							audioFile.Seek(32, 0) // Skip OGG header
							continue
						}
						log.Printf("Error reading audio frame: %v", err)
						continue
					}

					if audioFrame != nil {
						// Send the audio packet (Opus typically uses 20ms samples)
						if err = audioTrack.WriteSample(media.Sample{Data: audioFrame, Duration: time.Millisecond * 20}); err != nil {
							// If writing fails because connection closed, exit routine
							if peerConnection.ConnectionState() == webrtc.PeerConnectionStateClosed {
								log.Printf("Peer connection closed (%s), stopping audio routine", peerConnection.ConnectionState().String())
								return
							}
							log.Printf("Error writing audio sample: %v", err)
							continue
						}
						
						packetCount++
						if packetCount%50 == 0 { // Log every 50 packets
							log.Printf("Sent %d audio packets", packetCount)
						}
					}

					// Sleep to maintain audio timing
					time.Sleep(time.Millisecond * 20)
				}
			}()
		} else {
			// If no audio track, create a dummy channel
			go func() { audioRoutineStopped <- true }()
		}

		log.Println("Both video and audio streaming routines started, waiting for connection to end...")
		
		// Wait for connection to close or routines to stop
		// Only exit this when the connection truly ends
		for {
			select {
			case <-videoRoutineStopped:
				log.Println("Video routine has stopped")
			case <-audioRoutineStopped:
				log.Println("Audio routine has stopped")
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

// nextAudioFrame reads the next audio frame from the file
func nextAudioFrame(file *os.File) ([]byte, error) {
	// Read an Opus packet (typically 40-1275 bytes)
	// For simplicity, we'll read a fixed size buffer
	buf := make([]byte, 960) // typical for Opus
	n, err := file.Read(buf)
	if err != nil {
		return nil, err
	}

	return buf[:n], nil
}