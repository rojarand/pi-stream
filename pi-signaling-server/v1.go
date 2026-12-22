package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"pi-common/auth"
	"pi-common/protocol"
)

// Timing of the v1 protocol (spec sections 6.4, 9.2 and 10).
const (
	defaultHelloTimeout = 5 * time.Second
	defaultPingInterval = 15 * time.Second
	writeTimeout        = 10 * time.Second
	sendQueueSize       = 256
	// Per-connection message rate limit (fixed window).
	rateWindow   = 10 * time.Second
	rateMessages = 300
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// hub implements the v1 signaling protocol. All routing state is in memory (spec section 10).
type hub struct {
	verifier     *auth.Verifier
	now          func() time.Time
	helloTimeout time.Duration
	pingInterval time.Duration
	upgrader     websocket.Upgrader

	mu         sync.Mutex
	machines   map[string]*conn          // machine ID -> connection
	viewers    map[string]map[*conn]bool // account ID -> viewer connections
	streams    map[string]*stream        // stream ID -> parties
	usedGrants map[string]time.Time      // grant jti -> expiry
	revoked    map[string]time.Time      // machine ID -> rejected until
}

type stream struct {
	id      string
	viewer  *conn
	machine *conn
}

type conn struct {
	hub  *hub
	ws   *websocket.Conn
	send chan []byte

	closeOnce sync.Once
	done      chan struct{}

	// Set once by hello (read loop), read under hub.mu afterwards.
	role      string
	id        string // account ID (viewer) or machine ID
	accountID string
	sessionID string

	expMu    sync.Mutex
	tokenExp time.Time
	expTimer *time.Timer

	rateStart time.Time
	rateCount int
}

func newHub(verifier *auth.Verifier) *hub {
	return &hub{
		verifier:     verifier,
		now:          time.Now,
		helloTimeout: defaultHelloTimeout,
		pingInterval: defaultPingInterval,
		upgrader: websocket.Upgrader{
			// Authentication is token-based (hello), never cookie-based, so any origin may connect.
			CheckOrigin: func(*http.Request) bool { return true },
		},
		machines:   map[string]*conn{},
		viewers:    map[string]map[*conn]bool{},
		streams:    map[string]*stream{},
		usedGrants: map[string]time.Time{},
		revoked:    map[string]time.Time{},
	}
}

// ServeWS upgrades a request on /v1/ws.
func (h *hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	ws, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &conn{hub: h, ws: ws, send: make(chan []byte, sendQueueSize), done: make(chan struct{})}
	go c.writeLoop()
	c.readLoop()
}

// --- connection I/O ---

func (c *conn) writeLoop() {
	ping := time.NewTicker(c.hub.pingInterval)
	defer ping.Stop()
	for {
		select {
		case msg := <-c.send:
			_ = c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := c.ws.WriteMessage(websocket.TextMessage, msg); err != nil {
				c.close(0, "")
				return
			}
		case <-ping.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				c.close(0, "")
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *conn) readLoop() {
	defer func() {
		c.close(0, "")
		c.hub.unregister(c)
	}()
	c.ws.SetReadLimit(protocol.MaxMessageBytes)
	_ = c.ws.SetReadDeadline(time.Now().Add(c.hub.helloTimeout))
	pongWait := 2*c.hub.pingInterval + 5*time.Second
	c.ws.SetPongHandler(func(string) error {
		return c.ws.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			if c.role == "" && isTimeout(err) {
				c.close(protocol.CloseUnauthorized, "hello expected")
			}
			return
		}
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil || env.Type == "" {
			c.close(protocol.CloseInvalidMessage, "invalid message")
			return
		}
		if c.role == "" {
			if env.Type != protocol.TypeHello || !c.hub.hello(c, env) {
				if env.Type != protocol.TypeHello {
					c.close(protocol.CloseUnauthorized, "hello expected")
				}
				return
			}
			_ = c.ws.SetReadDeadline(time.Now().Add(pongWait))
			continue
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(pongWait))
		if !c.allowMessage() {
			c.sendError(protocol.ErrRateLimited, "too many messages", env.ID)
			continue
		}
		c.hub.handle(c, env)
	}
}

func isTimeout(err error) bool {
	var ne interface{ Timeout() bool }
	return errors.As(err, &ne) && ne.Timeout()
}

func (c *conn) allowMessage() bool {
	now := c.hub.now()
	if now.Sub(c.rateStart) >= rateWindow {
		c.rateStart, c.rateCount = now, 0
	}
	c.rateCount++
	return c.rateCount <= rateMessages
}

// close ends the connection, sending a close frame with code (if not 0) first.
func (c *conn) close(code int, reason string) {
	c.closeOnce.Do(func() {
		if code != 0 {
			_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
		}
		close(c.done)
		_ = c.ws.Close()
		c.expMu.Lock()
		if c.expTimer != nil {
			c.expTimer.Stop()
		}
		c.expMu.Unlock()
	})
}

func (c *conn) sendEnvelope(env protocol.Envelope) {
	data, err := json.Marshal(env)
	if err != nil {
		return
	}
	select {
	case c.send <- data:
	case <-c.done:
	default:
		// The client does not read fast enough; drop it rather than block the hub.
		log.Printf("%s %s: send queue full, closing", c.role, c.id)
		go c.close(0, "")
	}
}

func (c *conn) sendMessage(msgType, streamID string, payload any) {
	env, err := protocol.NewEnvelope(msgType, streamID, payload)
	if err != nil {
		return
	}
	c.sendEnvelope(env)
}

func (c *conn) sendError(code, message, ref string) {
	c.sendMessage(protocol.TypeError, "", protocol.Error{Code: code, Message: message, Ref: ref})
}

// setTokenExpiry (re)arms the timer that closes the connection when its token expires unrefreshed.
func (c *conn) setTokenExpiry(exp time.Time) {
	c.expMu.Lock()
	defer c.expMu.Unlock()
	c.tokenExp = exp
	if c.expTimer != nil {
		c.expTimer.Stop()
	}
	c.expTimer = time.AfterFunc(exp.Sub(c.hub.now()), func() {
		c.close(protocol.CloseTokenExpired, "token expired")
	})
}

// --- protocol ---

// hello authenticates the connection. It returns false after closing the connection.
func (h *hub) hello(c *conn, env protocol.Envelope) bool {
	var p protocol.Hello
	if json.Unmarshal(env.Payload, &p) != nil || p.Token == "" {
		c.close(protocol.CloseUnauthorized, "token required")
		return false
	}
	if claims, err := h.verifier.Verify(p.Token, auth.TypeAccess, auth.AudienceSignaling); err == nil {
		c.role, c.id, c.accountID, c.sessionID = protocol.RoleViewer, claims.Subject, claims.Subject, claims.SessionID
		c.setTokenExpiry(claims.Expiry())
		h.registerViewer(c)
		return true
	}
	claims, err := h.verifier.Verify(p.Token, auth.TypeMachine, auth.AudienceSignaling)
	if err != nil || claims.AccountID == "" {
		c.close(protocol.CloseUnauthorized, "invalid token")
		return false
	}
	c.role, c.id, c.accountID = protocol.RoleMachine, claims.Subject, claims.AccountID
	if !h.registerMachine(c) {
		c.close(protocol.CloseRevoked, "machine revoked")
		return false
	}
	c.setTokenExpiry(claims.Expiry())
	return true
}

func (h *hub) registerViewer(c *conn) {
	h.mu.Lock()
	if h.viewers[c.accountID] == nil {
		h.viewers[c.accountID] = map[*conn]bool{}
	}
	h.viewers[c.accountID][c] = true
	presence := protocol.Presence{Machines: []protocol.MachinePresence{}}
	for id, m := range h.machines {
		if m.accountID == c.accountID {
			presence.Machines = append(presence.Machines, protocol.MachinePresence{MachineID: id, Online: true})
		}
	}
	h.mu.Unlock()
	c.sendMessage(protocol.TypeWelcome, "", protocol.Welcome{Role: protocol.RoleViewer, ID: c.id})
	c.sendMessage(protocol.TypePresence, "", presence)
	log.Printf("viewer of account %s connected", c.accountID)
}

func (h *hub) registerMachine(c *conn) bool {
	h.mu.Lock()
	if until, ok := h.revoked[c.id]; ok {
		if h.now().Before(until) {
			h.mu.Unlock()
			return false
		}
		delete(h.revoked, c.id)
	}
	old := h.machines[c.id]
	h.machines[c.id] = c
	viewers := h.viewersLocked(c.accountID)
	h.mu.Unlock()
	if old != nil {
		old.close(websocket.CloseNormalClosure, "replaced by a new connection")
	}
	c.sendMessage(protocol.TypeWelcome, "", protocol.Welcome{Role: protocol.RoleMachine, ID: c.id})
	for _, v := range viewers {
		v.sendMessage(protocol.TypePresenceChanged, "", protocol.MachinePresence{MachineID: c.id, Online: true})
	}
	log.Printf("machine %s connected", c.id)
	return true
}

func (h *hub) viewersLocked(accountID string) []*conn {
	var out []*conn
	for v := range h.viewers[accountID] {
		out = append(out, v)
	}
	return out
}

func (h *hub) unregister(c *conn) {
	if c.role == "" {
		return
	}
	h.mu.Lock()
	var notify []*conn
	switch c.role {
	case protocol.RoleViewer:
		delete(h.viewers[c.accountID], c)
		if len(h.viewers[c.accountID]) == 0 {
			delete(h.viewers, c.accountID)
		}
	case protocol.RoleMachine:
		if h.machines[c.id] == c {
			delete(h.machines, c.id)
			notify = h.viewersLocked(c.accountID)
		}
	}
	// Losing signaling does not end established media (spec section 9.2 rule 4): only the
	// routing of this connection's streams is dropped.
	for id, s := range h.streams {
		if s.viewer == c || s.machine == c {
			delete(h.streams, id)
		}
	}
	h.mu.Unlock()
	for _, v := range notify {
		v.sendMessage(protocol.TypePresenceChanged, "", protocol.MachinePresence{MachineID: c.id, Online: false})
	}
	log.Printf("%s %s disconnected", c.role, c.id)
}

func (h *hub) handle(c *conn, env protocol.Envelope) {
	switch env.Type {
	case protocol.TypeAuth:
		h.reauth(c, env)
	case protocol.TypeStreamStart:
		if c.role != protocol.RoleViewer {
			c.sendError(protocol.ErrNotAllowed, "only viewers start streams", env.ID)
			return
		}
		h.startStream(c, env)
	case protocol.TypeOffer, protocol.TypeAnswer, protocol.TypeCandidate, protocol.TypeStreamEnd:
		h.relay(c, env)
	case protocol.TypeInventoryChanged:
		if c.role != protocol.RoleMachine {
			c.sendError(protocol.ErrNotAllowed, "only machines report inventory changes", env.ID)
			return
		}
		h.mu.Lock()
		viewers := h.viewersLocked(c.accountID)
		h.mu.Unlock()
		for _, v := range viewers {
			v.sendMessage(protocol.TypeInventoryChanged, "", protocol.InventoryChanged{MachineID: c.id})
		}
	case protocol.TypeHello:
		c.sendError(protocol.ErrNotAllowed, "already authenticated", env.ID)
	default:
		c.sendError(protocol.ErrUnknownType, "unknown message type "+env.Type, env.ID)
	}
}

func (h *hub) reauth(c *conn, env protocol.Envelope) {
	var p protocol.Auth
	if json.Unmarshal(env.Payload, &p) != nil {
		c.sendError(protocol.ErrInvalidMessage, "invalid auth payload", env.ID)
		return
	}
	wantType := auth.TypeAccess
	if c.role == protocol.RoleMachine {
		wantType = auth.TypeMachine
	}
	claims, err := h.verifier.Verify(p.Token, wantType, auth.AudienceSignaling)
	if err != nil || claims.Subject != c.id {
		c.close(protocol.CloseUnauthorized, "invalid token")
		return
	}
	c.setTokenExpiry(claims.Expiry())
}

func (h *hub) startStream(c *conn, env protocol.Envelope) {
	if !uuidPattern.MatchString(env.Stream) {
		c.sendError(protocol.ErrInvalidMessage, "stream must be a lower-case UUID", env.ID)
		return
	}
	var p protocol.StreamStartViewer
	if json.Unmarshal(env.Payload, &p) != nil {
		c.sendError(protocol.ErrInvalidMessage, "invalid stream.start payload", env.ID)
		return
	}
	end := func(reason string) {
		c.sendMessage(protocol.TypeStreamEnd, env.Stream, protocol.StreamEnd{Reason: reason})
	}
	claims, err := h.verifier.Verify(p.Grant, auth.TypeGrant, auth.AudienceSignaling)
	if err != nil || claims.Subject != c.accountID || claims.SessionID != c.sessionID || claims.ID == "" ||
		claims.MachineID == "" || claims.CameraID == "" {
		end(protocol.ReasonUnauthorized)
		return
	}
	h.mu.Lock()
	if _, exists := h.streams[env.Stream]; exists {
		h.mu.Unlock()
		c.sendError(protocol.ErrDuplicate, "stream ID already in use", env.ID)
		return
	}
	now := h.now()
	for jti, exp := range h.usedGrants {
		if !now.Before(exp) {
			delete(h.usedGrants, jti)
		}
	}
	if _, used := h.usedGrants[claims.ID]; used {
		h.mu.Unlock()
		end(protocol.ReasonUnauthorized)
		return
	}
	h.usedGrants[claims.ID] = claims.Expiry()
	machine := h.machines[claims.MachineID]
	if machine == nil || machine.accountID != c.accountID {
		h.mu.Unlock()
		end(protocol.ReasonMachineOffline)
		return
	}
	h.streams[env.Stream] = &stream{id: env.Stream, viewer: c, machine: machine}
	h.mu.Unlock()
	machine.sendMessage(protocol.TypeStreamStart, env.Stream, protocol.StreamStartMachine{CameraID: claims.CameraID})
}

// relay forwards a stream message to the other party of the stream.
func (h *hub) relay(c *conn, env protocol.Envelope) {
	h.mu.Lock()
	s := h.streams[env.Stream]
	if s == nil || (s.viewer != c && s.machine != c) {
		h.mu.Unlock()
		// Late candidates and ends of streams that are already gone are normal.
		if env.Type == protocol.TypeOffer || env.Type == protocol.TypeAnswer {
			c.sendError(protocol.ErrNotAllowed, "unknown stream", env.ID)
		}
		return
	}
	if (env.Type == protocol.TypeOffer && c != s.machine) || (env.Type == protocol.TypeAnswer && c != s.viewer) {
		h.mu.Unlock()
		c.sendError(protocol.ErrNotAllowed, env.Type+" from the wrong party", env.ID)
		return
	}
	target := s.viewer
	if c == s.viewer {
		target = s.machine
	}
	if env.Type == protocol.TypeStreamEnd {
		delete(h.streams, env.Stream)
	}
	h.mu.Unlock()
	target.sendEnvelope(protocol.Envelope{Type: env.Type, Stream: env.Stream, Payload: env.Payload})
}

// ServeRevoke handles POST /internal/v1/machines/{id}/revoke from pi-account-server.
func (h *hub) ServeRevoke(w http.ResponseWriter, r *http.Request) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if _, err := h.verifier.Verify(strings.TrimPrefix(header, "Bearer "), auth.TypeService, auth.AudienceSignaling); err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	id := r.PathValue("id")
	h.mu.Lock()
	h.revoked[id] = h.now().Add(auth.MachineTokenLifetime)
	c := h.machines[id]
	h.mu.Unlock()
	if c != nil {
		c.close(protocol.CloseRevoked, "machine revoked")
	}
	log.Printf("machine %s revoked", id)
	w.WriteHeader(http.StatusNoContent)
}
