package main

import (
	"errors"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v3"
)

const (
	h264ClockRate = 90000
	rtpMTU        = 1200
)

var h264Capability = webrtc.RTPCodecCapability{
	MimeType:    webrtc.MimeTypeH264,
	ClockRate:   h264ClockRate,
	SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f",
	RTCPFeedback: []webrtc.RTCPFeedback{
		{Type: "goog-remb"},
		{Type: "ccm", Parameter: "fir"},
		{Type: "nack"},
		{Type: "nack", Parameter: "pli"},
	},
}

// Session is one WebRTC connection to a viewer.
type Session struct {
	id      int
	pc      *webrtc.PeerConnection
	track   *webrtc.TrackLocalStaticRTP
	capture *VideoCapture

	packetizer rtp.Packetizer
	connected  atomic.Bool

	// Only accessed from the capture goroutine (WriteFrame).
	needKeyFrame bool
	firstFrame   time.Time
	baseTS       uint32
	framesSent   int

	mu                sync.Mutex
	remoteSet         bool
	pendingCandidates []webrtc.ICECandidateInit
	// Local candidates gathered before the offer was sent. Viewers create
	// their peer connection from the offer, so a candidate sent ahead of it
	// would be dropped (or applied to the viewer's previous connection).
	offerSent    bool
	pendingLocal []webrtc.ICECandidateInit

	done      chan struct{}
	closeOnce sync.Once
}

// NewSession creates a peer connection with a video track and sends an offer.
func NewSession(id int, api *webrtc.API, iceServers []webrtc.ICEServer, capture *VideoCapture, sig *SignalingClient) (*Session, error) {
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return nil, err
	}
	track, err := webrtc.NewTrackLocalStaticRTP(h264Capability, "video", "pi-camera")
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}

	s := &Session{
		id:           id,
		pc:           pc,
		track:        track,
		capture:      capture,
		needKeyFrame: true,
		done:         make(chan struct{}),
		// Payload type and SSRC are overwritten by TrackLocalStaticRTP.
		packetizer: rtp.NewPacketizer(rtpMTU, 0, 0, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), h264ClockRate),
	}

	go s.readRTCP(sender)

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("[session %d] peer connection state: %s", id, state)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.connected.Store(true)
			capture.RequestKeyFrame()
		case webrtc.PeerConnectionStateDisconnected:
			// May recover; pion moves to Failed if it does not.
			s.connected.Store(false)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			s.Close()
		}
	})
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		init := c.ToJSON()
		s.mu.Lock()
		if !s.offerSent {
			s.pendingLocal = append(s.pendingLocal, init)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.sendCandidate(sig, init)
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		s.Close()
		return nil, err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		s.Close()
		return nil, err
	}
	if err := sig.Send("offer", pc.LocalDescription()); err != nil {
		s.Close()
		return nil, err
	}
	s.mu.Lock()
	s.offerSent = true
	early := s.pendingLocal
	s.pendingLocal = nil
	s.mu.Unlock()
	for _, c := range early {
		s.sendCandidate(sig, c)
	}
	log.Printf("[session %d] offer sent, waiting for viewer", id)
	return s, nil
}

func (s *Session) sendCandidate(sig *SignalingClient, c webrtc.ICECandidateInit) {
	if err := sig.Send("candidate", c); err != nil {
		log.Printf("[session %d] send candidate: %v", s.id, err)
	}
}

// readRTCP drains RTCP (required for interceptors such as NACK to work) and
// turns viewer keyframe requests into encoder keyframes.
func (s *Session) readRTCP(sender *webrtc.RTPSender) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
				log.Printf("[session %d] RTCP read ended: %v", s.id, err)
			}
			return
		}
		for _, p := range pkts {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.capture.RequestKeyFrame()
			}
		}
	}
}

// SetAnswer applies the viewer's answer and any candidates that arrived early.
func (s *Session) SetAnswer(answer webrtc.SessionDescription) error {
	if err := s.pc.SetRemoteDescription(answer); err != nil {
		return err
	}
	s.mu.Lock()
	s.remoteSet = true
	pending := s.pendingCandidates
	s.pendingCandidates = nil
	s.mu.Unlock()
	for _, c := range pending {
		if err := s.pc.AddICECandidate(c); err != nil {
			log.Printf("[session %d] add candidate: %v", s.id, err)
		}
	}
	log.Printf("[session %d] answer applied", s.id)
	return nil
}

// AddCandidate adds a remote ICE candidate, queueing it until the answer is set.
func (s *Session) AddCandidate(c webrtc.ICECandidateInit) error {
	s.mu.Lock()
	if !s.remoteSet {
		s.pendingCandidates = append(s.pendingCandidates, c)
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.pc.AddICECandidate(c)
}

// WriteFrame sends one encoded frame. Called from the capture goroutine.
// Until the first keyframe after connecting, frames are dropped so that the
// viewer's decoder starts from a clean IDR with SPS/PPS.
func (s *Session) WriteFrame(f Frame) {
	if !s.connected.Load() {
		s.needKeyFrame = true
		return
	}
	if s.needKeyFrame {
		if !f.IsKeyFrame || !f.HasParams {
			s.capture.RequestKeyFrame()
			return
		}
		s.needKeyFrame = false
		log.Printf("[session %d] starting video at keyframe", s.id)
	}

	// RTP timestamps follow the real capture clock, so the browser's
	// jitter buffer sees exact frame spacing even if frames were dropped.
	if s.firstFrame.IsZero() {
		s.firstFrame = f.Captured
		s.baseTS = uint32(time.Now().UnixNano())
	}
	ts := s.baseTS + uint32(f.Captured.Sub(s.firstFrame)*h264ClockRate/time.Second)

	for _, p := range s.packetizer.Packetize(f.Data, 0) {
		p.Timestamp = ts
		if err := s.track.WriteRTP(p); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			log.Printf("[session %d] write RTP: %v", s.id, err)
			return
		}
	}
	s.framesSent++
}

// Done is closed when the session has ended.
func (s *Session) Done() <-chan struct{} { return s.done }

// Close tears down the peer connection. Safe to call multiple times.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		s.connected.Store(false)
		close(s.done)
		go func() {
			if err := s.pc.Close(); err != nil {
				log.Printf("[session %d] close: %v", s.id, err)
			}
		}()
		log.Printf("[session %d] closed", s.id)
	})
}
