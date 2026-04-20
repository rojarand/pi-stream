package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// MediaReader is a common interface for both camera and file video readers
type MediaReader interface {
	Read(p []byte) (int, error)
	Close() error
}

// PiStreamer handles video/audio capture and WebRTC publishing
type PiStreamer struct {
	signalingURL string
	room         string
	videoSource  string      // "camera" or "file"
	videoDevice  string
	videoFile    string
	audioDevice  string
	fps          int
	width        int
	height       int

	pc          *webrtc.PeerConnection
	signaling   *SignalingClient
	videoTrack  *webrtc.TrackLocalStaticSample
	audioTrack  *webrtc.TrackLocalStaticSample
	videoReader MediaReader  // Using the common interface
	audioReader *AudioReader
	running     bool
	wg          sync.WaitGroup
}

// NewPiStreamer creates a new PiStreamer
func NewPiStreamer(signalingURL, room, videoSource, videoDevice, videoFile, audioDevice string, fps, width, height int) *PiStreamer {
	return &PiStreamer{
		signalingURL: signalingURL,
		room:         room,
		videoSource:  videoSource,
		videoDevice:  videoDevice,
		videoFile:    videoFile,
		audioDevice:  audioDevice,
		fps:          fps,
		width:        width,
		height:       height,
		running:      true,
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

	log.Printf("Created video and audio tracks")

	// Process signaling messages
	for msg := range p.signaling.msgCh {
		if !p.running {
			break
		}

		switch msg.Type {
		case "join":
			log.Printf("Browser joined room - initializing video/audio and creating offer")
			// Initialize video reader if not already initialized
			if p.videoReader == nil {
				if p.videoSource == "file" {
					videoFileReader, err := openVideoFile(p.videoFile)
					if err != nil {
						log.Printf("No video file: %v (continuing without video)", err)
						p.videoReader = nil
					} else {
						log.Printf("Video file initialized successfully: %s", p.videoFile)
						p.videoReader = videoFileReader
						p.wg.Add(1)
						go p.startVideoCapture()
					}
				} else {
					videoReader, err := openCamera(p.videoDevice, p.width, p.height, p.fps)
					if err != nil {
						log.Printf("No video: %v (continuing without video)", err)
						p.videoReader = nil
					} else {
						log.Printf("Video capture initialized successfully")
						p.videoReader = videoReader
						p.wg.Add(1)
						go p.startVideoCapture()
					}
				}
			}
			
			// Initialize audio reader if not already initialized
			if p.audioReader == nil {
				p.audioReader, err = openMic(p.audioDevice)
				if err != nil {
					log.Printf("No audio: %v (continuing without audio)", err)
					p.audioReader = nil
				} else {
					log.Printf("Audio capture initialized successfully")
					p.wg.Add(1)
					go p.startAudioCapture()
				}
			}
			
			if err := p.handleJoin(msg); err != nil {
				log.Printf("Join error: %v", err)
			}
		case "offer":
			log.Printf("Received offer from peer")
			if err := p.handleOffer(msg); err != nil {
				log.Printf("Offer error: %v", err)
			}
		case "answer":
			log.Printf("Received answer from peer")
			if err := p.handleAnswer(msg); err != nil {
				log.Printf("Answer error: %v", err)
			}
		case "candidate":
			log.Printf("Received ICE candidate")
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
	// 3. Close audio reader
	if p.audioReader != nil {
		p.audioReader.Close()
	}
	// 4. Close video reader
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
		log.Printf("Error adding video track: %v", err)
		pc.Close()
		return err
	}
	if _, err := pc.AddTrack(p.audioTrack); err != nil {
		log.Printf("Error adding audio track: %v", err)
		pc.Close()
		return err
	}

	log.Printf("Added video and audio tracks to peer connection")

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
		log.Printf("WebRTC connection state: %s", state)
		if state == webrtc.PeerConnectionStateFailed ||
			state == webrtc.PeerConnectionStateDisconnected {
			p.running = false
		}
	})
	
	pc.OnTrack(func(track *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		log.Printf("Peer tried to add track with codec: %s", track.Codec().MimeType)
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

// startVideoCapture reads H.264 Annex B NAL units from video source, converts to AVCC, and sends to WebRTC
func (p *PiStreamer) startVideoCapture() {
	defer p.wg.Done()

	reader := bufio.NewReader(p.videoReader)
	var nalBuf []byte
	var frameNALs [][]byte // NALs accumulated for current frame
	var spsNAL []byte      // SPS (NAL type 7) - cached for keyframes
	var ppsNAL []byte      // PPS (NAL type 8) - cached for keyframes
	frameCount := 0
	nalLogCount := 0
	spssent := false         // Track if SPS/PPS have been sent at least once

	for {
		if !p.running {
			return
		}

		// Read bytes looking for NAL start codes
		b, err := reader.ReadByte()
		if err != nil {
			if err == io.EOF {
				log.Println("Video capture ended (EOF)")
				// For file readers, loop back to the beginning
				if fileReader, ok := p.videoReader.(*VideoFileReader); ok {
					log.Println("Restarting video file from beginning")
					_, seekErr := fileReader.file.Seek(0, 0)
					if seekErr != nil {
						log.Printf("Error seeking to beginning of file: %v", seekErr)
						return
					}
					// Create a new buffered reader for the reset file
					reader = bufio.NewReader(p.videoReader)
					continue
				}
				return
			}
			log.Printf("Video read error: %v", err)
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
			// Limit buffer size to prevent memory issues
			if len(nalBuf) > 10*1024*1024 {
				log.Printf("NAL buffer too large (%d), resetting", len(nalBuf))
				nalBuf = nil
				frameNALs = frameNALs[:0]
			}
			continue
		}

		// Found start code — process the previous NAL unit if we have one
		if len(nalBuf) > startCodeLen {
			// Extract the previous NAL unit (everything before the start code)
			prevNAL := nalBuf[:len(nalBuf)-startCodeLen]
			
			// Only process if we have actual data (not just the start code at the beginning)
			if len(prevNAL) > 0 {
				// Determine if this is the first NAL in the stream (may start with start code)
				if len(prevNAL) >= 4 && prevNAL[0] == 0 && prevNAL[1] == 0 && 
				   ((prevNAL[2] == 0 && prevNAL[3] == 1) || (prevNAL[2] == 1)) {
					// This looks like a start code at the beginning, skip it
					if len(prevNAL) == 4 || len(prevNAL) == 3 {
						// This is just a start code, nothing to process
					} else {
						// There's more data after the start code, extract the actual NAL
						if prevNAL[2] == 0 { // 4-byte start code (00 00 00 01)
							prevNAL = prevNAL[4:]
						} else { // 3-byte start code (00 00 01)
							prevNAL = prevNAL[3:]
						}
						
						if len(prevNAL) > 0 {
							nalType := prevNAL[0] & 0x1F

							// Log first few NAL types for debugging
							if nalLogCount < 50 {  // Increase initial logging
								log.Printf("Video: NAL[%d] type=%d (%s), size=%d", nalLogCount, nalType, nalTypeName(nalType), len(prevNAL))
								nalLogCount++
							}

							// Cache SPS/PPS for inclusion with keyframes
							if nalType == 7 {
								spsNAL = make([]byte, len(prevNAL))
								copy(spsNAL, prevNAL)
								log.Printf("Video: Cached SPS, size=%d", len(spsNAL))
							} else if nalType == 8 {
								ppsNAL = make([]byte, len(prevNAL))
								copy(ppsNAL, prevNAL)
								log.Printf("Video: Cached PPS, size=%d", len(ppsNAL))
							}

							frameNALs = append(frameNALs, prevNAL)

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

								// For the very first packet, or for IDR frames when SPS/PPS haven't been sent yet,
								// include SPS/PPS headers to ensure browser can decode the video
								if !spssent || (nalType == 5 && spsNAL != nil && ppsNAL != nil) {
									if spsNAL != nil && ppsNAL != nil {
										// Prepend SPS and PPS to the sample
										avcc := make([]byte, 4+len(spsNAL))
										avcc[0] = byte(len(spsNAL) >> 24)
										avcc[1] = byte(len(spsNAL) >> 16)
										avcc[2] = byte(len(spsNAL) >> 8)
										avcc[3] = byte(len(spsNAL))
										copy(avcc[4:], spsNAL)
										avccSample = append(avccSample, avcc...)

										avcc = make([]byte, 4+len(ppsNAL))
										avcc[0] = byte(len(ppsNAL) >> 24)
										avcc[1] = byte(len(ppsNAL) >> 16)
										avcc[2] = byte(len(ppsNAL) >> 8)
										avcc[3] = byte(len(ppsNAL))
										copy(avcc[4:], ppsNAL)
										avccSample = append(avccSample, avcc...)

										// Mark that we've sent SPS/PPS at least once
										if !spssent {
											spssent = true
											log.Printf("SPS/PPS sent with first frame")
										}
									}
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
									Duration: time.Duration(1000/p.fps) * time.Millisecond, // Match FPS
								}); err != nil {
									log.Printf("Video write error: %v", err)
									return
								}

								frameNALs = frameNALs[:0]
							}
						}
					}
				} else {
					// Regular NAL unit (not starting with a start code)
					nalType := prevNAL[0] & 0x1F

					// Log first few NAL types for debugging
					if nalLogCount < 50 {  // Increase initial logging
						log.Printf("Video: NAL[%d] type=%d (%s), size=%d", nalLogCount, nalType, nalTypeName(nalType), len(prevNAL))
						nalLogCount++
					}

					// Cache SPS/PPS for inclusion with keyframes
					if nalType == 7 {
						spsNAL = make([]byte, len(prevNAL))
						copy(spsNAL, prevNAL)
						log.Printf("Video: Cached SPS, size=%d", len(spsNAL))
					} else if nalType == 8 {
						ppsNAL = make([]byte, len(prevNAL))
						copy(ppsNAL, prevNAL)
						log.Printf("Video: Cached PPS, size=%d", len(ppsNAL))
					}

					frameNALs = append(frameNALs, prevNAL)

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

						// For the very first packet, or for IDR frames when SPS/PPS haven't been sent yet,
						// include SPS/PPS headers to ensure browser can decode the video
						if !spssent || (nalType == 5 && spsNAL != nil && ppsNAL != nil) {
							if spsNAL != nil && ppsNAL != nil {
								// Prepend SPS and PPS to the sample
								avcc := make([]byte, 4+len(spsNAL))
								avcc[0] = byte(len(spsNAL) >> 24)
								avcc[1] = byte(len(spsNAL) >> 16)
								avcc[2] = byte(len(spsNAL) >> 8)
								avcc[3] = byte(len(spsNAL))
								copy(avcc[4:], spsNAL)
								avccSample = append(avccSample, avcc...)

								avcc = make([]byte, 4+len(ppsNAL))
								avcc[0] = byte(len(ppsNAL) >> 24)
								avcc[1] = byte(len(ppsNAL) >> 16)
								avcc[2] = byte(len(ppsNAL) >> 8)
								avcc[3] = byte(len(ppsNAL))
								copy(avcc[4:], ppsNAL)
								avccSample = append(avccSample, avcc...)

								// Mark that we've sent SPS/PPS at least once
								if !spssent {
									spssent = true
									log.Printf("SPS/PPS sent with first frame")
								}
							}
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
							Duration: time.Duration(1000/p.fps) * time.Millisecond, // Match FPS
						}); err != nil {
							log.Printf("Video write error: %v", err)
							return
						}

						frameNALs = frameNALs[:0]
					}
				}
			}
		}
		
		// Keep only the start code in the buffer to look for next NAL
		nalBuf = nalBuf[len(nalBuf)-startCodeLen:]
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
}