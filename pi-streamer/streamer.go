package main

import (
	"context"
	"errors"
	"log"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v3"

	"pi-common/protocol"
)

const (
	retryDelay             = 3 * time.Second
	maxRetryDelay          = time.Minute
	revokedRetryDelay      = 5 * time.Minute
	statsInterval          = 10 * time.Second
	cameraScanPeriod       = 10 * time.Second
	credentialPollInterval = 5 * time.Second
	sessionQueueLen        = 30
	// Refresh the machine token after about two thirds of its lifetime (10 of 15 minutes).
	tokenRefreshFraction = 2.0 / 3.0
)

// minTokenRefreshDelay bounds the refresh interval (a variable so tests can shorten it).
var minTokenRefreshDelay = 10 * time.Second

type streamerConfig struct {
	AccountURL  string
	StateDir    string
	MaxSessions int
	Capture     CaptureConfig
	DefaultICE  []webrtc.ICEServer
	Version     string
}

// streamer runs the machine side of pi-stream (spec sections 3.3, 6.4, 8.3, 9.2, 10).
type streamer struct {
	cfg     streamerConfig
	api     *webrtc.API
	account *accountClient
	cred    credential

	token      protocol.MachineTokenResponse
	iceServers []webrtc.ICEServer
	// sig is the current signaling connection, nil while disconnected. SignalingClient.Send is
	// goroutine-safe, so sessions send from pion callbacks without going through the main loop.
	sig atomic.Pointer[SignalingClient]

	nodes     []string
	cameras   map[string]discoveredCamera // camera ID -> camera
	byPath    map[string]discoveredCamera // device path -> camera
	pipelines map[string]*pipeline        // device path -> running capture
	closing   map[string]chan struct{}    // device path -> pipeline being closed
	sessions  map[string]*activeSession   // stream ID -> session

	events chan func() // work posted from other goroutines, run on the main loop
}

type activeSession struct {
	session  *Session
	pipeline *pipeline
	// endedByViewer is set when the viewer sent stream.end, so we do not echo it.
	endedByViewer bool
}

func newStreamer(cfg streamerConfig, api *webrtc.API, cred credential) *streamer {
	return &streamer{
		cfg: cfg, api: api, account: newAccountClient(cfg.AccountURL), cred: cred,
		cameras: map[string]discoveredCamera{}, byPath: map[string]discoveredCamera{},
		pipelines: map[string]*pipeline{}, closing: map[string]chan struct{}{},
		sessions: map[string]*activeSession{}, events: make(chan func(), 64),
	}
}

// post runs f on the main loop.
func (s *streamer) post(f func()) {
	s.events <- f
}

// run connects and serves forever, reconnecting with backoff.
func (s *streamer) run(ctx context.Context) {
	delay := retryDelay
	for ctx.Err() == nil {
		err := s.connectAndServe(ctx)
		switch {
		case errors.Is(err, errCredentialRejected):
			log.Printf("The account server rejected this machine's credential: it was probably removed from its account. Pair it again (pi-streamer pair). Retrying in %s, or as soon as a new credential is stored.", revokedRetryDelay)
			s.waitForNewCredential(ctx, revokedRetryDelay)
			delay = retryDelay
			continue
		case err != nil:
			log.Printf("%v; retrying in %s", err, delay)
		}
		s.sleep(ctx, delay)
		delay = min(delay*2, maxRetryDelay)
		if err == nil {
			delay = retryDelay
		}
	}
}

// waitForNewCredential waits up to d, returning early when pairing stored a different credential.
func (s *streamer) waitForNewCredential(ctx context.Context, d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if cred, err := loadCredential(s.cfg.StateDir); err == nil && cred != s.cred {
			log.Printf("New machine credential found (machine %s)", cred.MachineID)
			s.cred = cred
			return
		}
		s.sleep(ctx, min(credentialPollInterval, time.Until(deadline)))
	}
}

// sleep waits while still running posted work (session teardown keeps working offline).
func (s *streamer) sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			return
		case <-ctx.Done():
			return
		case f := <-s.events:
			f()
		}
	}
}

func (s *streamer) refreshToken(ctx context.Context) error {
	tok, err := s.account.MachineToken(ctx, s.cred.Credential)
	if err != nil {
		return err
	}
	s.token = tok
	s.iceServers = s.cfg.DefaultICE
	if len(tok.ICEServers) > 0 {
		s.iceServers = nil
		for _, ice := range tok.ICEServers {
			s.iceServers = append(s.iceServers, webrtc.ICEServer{URLs: ice.URLs, Username: ice.Username, Credential: ice.Credential})
		}
	}
	return nil
}

func (s *streamer) tokenRefreshDelay() time.Duration {
	lifetime := time.Until(s.token.ExpiresAt)
	return max(time.Duration(float64(lifetime)*tokenRefreshFraction), minTokenRefreshDelay)
}

// connectAndServe gets a token, reports cameras, connects to signaling and serves until the
// connection is lost. Sessions survive signaling loss (spec section 9.2 rule 4).
func (s *streamer) connectAndServe(ctx context.Context) error {
	if err := s.refreshToken(ctx); err != nil {
		return err
	}
	if err := s.scanCameras(ctx, true); err != nil {
		return err
	}
	sig, err := DialSignaling(s.token.SignalingURL, s.token.Token, s.cfg.Version)
	if err != nil {
		return err
	}
	s.sig.Store(sig)
	defer func() {
		s.sig.Store(nil)
		_ = sig.Close()
	}()
	log.Printf("Connected to signaling server %s as machine %s", s.token.SignalingURL, s.token.MachineID)

	refresh := time.NewTimer(s.tokenRefreshDelay())
	defer refresh.Stop()
	scan := time.NewTicker(cameraScanPeriod)
	defer scan.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case env, ok := <-sig.Messages:
			if !ok {
				if sig.CloseCode == protocol.CloseRevoked {
					return errCredentialRejected
				}
				return errors.New("signaling connection lost")
			}
			s.handle(env)
		case f := <-s.events:
			f()
		case <-refresh.C:
			if err := s.refreshToken(ctx); err != nil {
				return err
			}
			if err := sig.Send(protocol.TypeAuth, "", protocol.Auth{Token: s.token.Token}); err != nil {
				return err
			}
			refresh.Reset(s.tokenRefreshDelay())
		case <-scan.C:
			if nodes := videoNodes(); !equalStrings(nodes, s.nodes) {
				if err := s.scanCameras(ctx, false); err != nil {
					return err
				}
				_ = sig.Send(protocol.TypeInventoryChanged, "", struct{}{})
			}
		}
	}
}

// scanCameras discovers cameras and reports them to the account server (spec section 10).
func (s *streamer) scanCameras(ctx context.Context, initial bool) error {
	nodes := videoNodes()
	known := map[string]discoveredCamera{}
	for path := range s.pipelines {
		if cam, ok := s.byPath[path]; ok {
			known[path] = cam // open devices are not probed again
		}
	}
	found := discoverCameras(nodes, known)
	reported := make([]protocol.ReportedCamera, 0, len(found))
	for _, c := range found {
		reported = append(reported, protocol.ReportedCamera{DeviceID: c.DeviceID, Name: c.Name})
	}
	records, err := s.account.ReportCameras(ctx, s.token.Token, reported)
	if err != nil {
		return err
	}
	byDevice := map[string]discoveredCamera{}
	for _, c := range found {
		byDevice[c.DeviceID] = c
	}
	s.cameras = map[string]discoveredCamera{}
	s.byPath = map[string]discoveredCamera{}
	for _, r := range records {
		if c, ok := byDevice[r.DeviceID]; ok && r.Status == protocol.CameraAvailable {
			s.cameras[r.ID] = c
			s.byPath[c.Path] = c
		}
	}
	s.nodes = nodes
	if initial || len(found) > 0 {
		log.Printf("Cameras: %d available (%s)", len(s.cameras), describeCameras(found))
	}
	return nil
}

func describeCameras(cams []discoveredCamera) string {
	out := ""
	for i, c := range cams {
		if i > 0 {
			out += ", "
		}
		out += c.Path + " " + c.DeviceID
	}
	if out == "" {
		return "none"
	}
	return out
}

func (s *streamer) handle(env protocol.Envelope) {
	switch env.Type {
	case protocol.TypeStreamStart:
		p, err := decode[protocol.StreamStartMachine](env)
		if err != nil {
			return
		}
		s.startSession(env.Stream, p.CameraID)
	case protocol.TypeAnswer:
		a := s.sessions[env.Stream]
		p, err := decode[protocol.SDP](env)
		if a == nil || err != nil {
			return
		}
		if err := a.session.SetAnswer(p.SDP); err != nil {
			log.Printf("[session %s] set answer: %v", env.Stream, err)
		}
	case protocol.TypeCandidate:
		a := s.sessions[env.Stream]
		p, err := decode[protocol.Candidate](env)
		if a == nil || err != nil {
			return
		}
		if err := a.session.AddCandidate(webrtc.ICECandidateInit{Candidate: p.Candidate, SDPMid: p.SDPMid, SDPMLineIndex: p.SDPMLineIndex}); err != nil {
			log.Printf("[session %s] add candidate: %v", env.Stream, err)
		}
	case protocol.TypeStreamEnd:
		if a := s.sessions[env.Stream]; a != nil {
			log.Printf("[session %s] ended by the viewer", env.Stream)
			a.endedByViewer = true
			a.session.Close()
		}
	case protocol.TypeError:
		if p, err := decode[protocol.Error](env); err == nil {
			log.Printf("Signaling error: %s: %s", p.Code, p.Message)
		}
	case protocol.TypeWelcome, protocol.TypePresence, protocol.TypePresenceChanged:
	default:
		log.Printf("Ignoring signaling message of type %q", env.Type)
	}
}

func (s *streamer) send(streamID, msgType string, payload any) error {
	sig := s.sig.Load()
	if sig == nil {
		return errors.New("signaling not connected")
	}
	return sig.Send(msgType, streamID, payload)
}

func (s *streamer) sendStreamEnd(streamID, reason string) {
	_ = s.send(streamID, protocol.TypeStreamEnd, protocol.StreamEnd{Reason: reason})
}

func (s *streamer) startSession(streamID, cameraID string) {
	if _, exists := s.sessions[streamID]; exists {
		return
	}
	cam, ok := s.cameras[cameraID]
	if !ok {
		log.Printf("[session %s] camera %s is not available", streamID, cameraID)
		s.sendStreamEnd(streamID, protocol.ReasonCameraUnavailable)
		return
	}
	if len(s.sessions) >= s.cfg.MaxSessions {
		log.Printf("[session %s] rejected: %d sessions already running (-max-sessions)", streamID, len(s.sessions))
		s.sendStreamEnd(streamID, protocol.ReasonBusy)
		return
	}
	p, err := s.pipelineFor(cam)
	if err != nil {
		log.Printf("[session %s] cannot open camera %s: %v", streamID, cam.Path, err)
		s.sendStreamEnd(streamID, protocol.ReasonCameraUnavailable)
		return
	}
	session, err := NewSession(streamID, s.api, s.iceServers, p.capture.RequestKeyFrame, func(msgType string, payload any) error {
		return s.send(streamID, msgType, payload)
	})
	if err != nil {
		log.Printf("[session %s] failed to start: %v", streamID, err)
		s.sendStreamEnd(streamID, protocol.ReasonFailed)
		s.releasePipeline(p, nil)
		return
	}
	a := &activeSession{session: session, pipeline: p}
	s.sessions[streamID] = a
	p.add(session, sessionQueueLen)
	log.Printf("[session %s] started for camera %s (%d sessions)", streamID, cam.Path, len(s.sessions))
	go func() {
		<-session.Done()
		s.post(func() { s.sessionEnded(streamID, a) })
	}()
}

func (s *streamer) sessionEnded(streamID string, a *activeSession) {
	if s.sessions[streamID] != a {
		return
	}
	delete(s.sessions, streamID)
	if !a.endedByViewer {
		s.sendStreamEnd(streamID, protocol.ReasonFailed)
	}
	s.releasePipeline(a.pipeline, a.session)
	log.Printf("[session %s] ended (%d sessions)", streamID, len(s.sessions))
}

// pipelineFor returns the running capture of a camera, opening it if needed.
func (s *streamer) pipelineFor(cam discoveredCamera) (*pipeline, error) {
	if p, ok := s.pipelines[cam.Path]; ok {
		return p, nil
	}
	if done, ok := s.closing[cam.Path]; ok {
		<-done // the previous capture of this device is still shutting down
	}
	var p *pipeline
	p, err := openPipeline(cam, s.cfg.Capture, func(err error) {
		s.post(func() { s.pipelineFailed(p) })
	})
	if err != nil {
		return nil, err
	}
	s.pipelines[cam.Path] = p
	return p, nil
}

// releasePipeline detaches a session and closes the capture when it was the last one.
func (s *streamer) releasePipeline(p *pipeline, session *Session) {
	remaining := 0
	if session != nil {
		remaining = p.remove(session)
	} else {
		p.mu.Lock()
		remaining = len(p.sinks)
		p.mu.Unlock()
	}
	if remaining > 0 || s.pipelines[p.camera.Path] != p {
		return
	}
	delete(s.pipelines, p.camera.Path)
	done := make(chan struct{})
	s.closing[p.camera.Path] = done
	log.Printf("camera %s: no sessions left, stopping capture", p.camera.Path)
	go func() {
		p.close()
		close(done)
		s.post(func() {
			if s.closing[p.camera.Path] == done {
				delete(s.closing, p.camera.Path)
			}
		})
	}()
}

// pipelineFailed ends the sessions of a camera whose capture stopped by itself.
func (s *streamer) pipelineFailed(p *pipeline) {
	if s.pipelines[p.camera.Path] != p {
		return
	}
	delete(s.pipelines, p.camera.Path)
	for id, a := range s.sessions {
		if a.pipeline == p {
			delete(s.sessions, id)
			s.sendStreamEnd(id, protocol.ReasonCameraUnavailable)
			a.session.Close()
		}
	}
	go p.close()
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
