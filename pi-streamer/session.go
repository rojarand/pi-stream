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

	"pi-common/protocol"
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

// signalSender sends a signaling message for this session's stream.
type signalSender func(msgType string, payload any) error

// Session is one WebRTC connection to a viewer, identified by its stream ID.
type Session struct {
	id              string
	pc              *webrtc.PeerConnection
	track           *webrtc.TrackLocalStaticRTP
	requestKeyFrame func()
	send            signalSender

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
func NewSession(id string, api *webrtc.API, iceServers []webrtc.ICEServer, requestKeyFrame func(), send signalSender) (*Session, error) {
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
		id:              id,
		pc:              pc,
		track:           track,
		requestKeyFrame: requestKeyFrame,
		send:            send,
		needKeyFrame:    true,
		done:            make(chan struct{}),
		// Payload type and SSRC are overwritten by TrackLocalStaticRTP.
		packetizer: rtp.NewPacketizer(rtpMTU, 0, 0, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), h264ClockRate),
	}

	go s.readRTCP(sender)

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("[session %s] peer connection state: %s", id, state)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			s.connected.Store(true)
			requestKeyFrame()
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
		s.sendCandidate(init)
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
	if err := send(protocol.TypeOffer, protocol.SDP{SDP: pc.LocalDescription().SDP}); err != nil {
		s.Close()
		return nil, err
	}
	s.mu.Lock()
	s.offerSent = true
	early := s.pendingLocal
	s.pendingLocal = nil
	s.mu.Unlock()
	for _, c := range early {
		s.sendCandidate(c)
	}
	log.Printf("[session %s] offer sent, waiting for viewer", id)
	return s, nil
}

func (s *Session) sendCandidate(c webrtc.ICECandidateInit) {
	if err := s.send(protocol.TypeCandidate, protocol.Candidate{Candidate: c.Candidate, SDPMid: c.SDPMid, SDPMLineIndex: c.SDPMLineIndex}); err != nil {
		log.Printf("[session %s] send candidate: %v", s.id, err)
	}
}

// readRTCP drains RTCP (required for interceptors such as NACK to work) and
// turns viewer keyframe requests into encoder keyframes.
func (s *Session) readRTCP(sender *webrtc.RTPSender) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
				log.Printf("[session %s] RTCP read ended: %v", s.id, err)
			}
			return
		}
		for _, p := range pkts {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.requestKeyFrame()
			}
		}
	}
}

// SetAnswer applies the viewer's answer and any candidates that arrived early.
func (s *Session) SetAnswer(sdp string) error {
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		return err
	}
	s.mu.Lock()
	s.remoteSet = true
	pending := s.pendingCandidates
	s.pendingCandidates = nil
	s.mu.Unlock()
	for _, c := range pending {
		if err := s.pc.AddICECandidate(c); err != nil {
			log.Printf("[session %s] add candidate: %v", s.id, err)
		}
	}
	log.Printf("[session %s] answer applied", s.id)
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
			s.requestKeyFrame()
			return
		}
		s.needKeyFrame = false
		log.Printf("[session %s] starting video at keyframe", s.id)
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
			log.Printf("[session %s] write RTP: %v", s.id, err)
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
				log.Printf("[session %s] close: %v", s.id, err)
			}
		}()
		log.Printf("[session %s] closed", s.id)
	})
}
