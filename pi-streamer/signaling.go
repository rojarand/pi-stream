package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"pi-common/protocol"
)

const (
	welcomeTimeout = 10 * time.Second
	// The server pings every 15 s; without a ping for this long the connection is dead.
	signalingReadTimeout  = 45 * time.Second
	signalingWriteTimeout = 10 * time.Second
)

// SignalingClient is an authenticated v1 connection to pi-signaling-server.
type SignalingClient struct {
	conn     *websocket.Conn
	writeMu  sync.Mutex
	Messages chan protocol.Envelope // closed when the connection is lost
	// CloseCode is the server's close code after Messages is closed (0 if none).
	CloseCode int
}

// DialSignaling connects, says hello with the machine token and waits for the welcome.
func DialSignaling(url, token, version string) (*SignalingClient, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(protocol.MaxMessageBytes)
	s := &SignalingClient{conn: conn, Messages: make(chan protocol.Envelope, 64)}
	if err := s.Send(protocol.TypeHello, "", protocol.Hello{Token: token, Client: protocol.ClientInfo{App: "pi-streamer", Version: version}}); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(welcomeTimeout))
	var env protocol.Envelope
	if err := conn.ReadJSON(&env); err != nil {
		conn.Close()
		var ce *websocket.CloseError
		if errors.As(err, &ce) {
			return nil, fmt.Errorf("signaling server closed the connection: %d %s", ce.Code, ce.Text)
		}
		return nil, err
	}
	if env.Type != protocol.TypeWelcome {
		conn.Close()
		return nil, fmt.Errorf("expected welcome, got %q", env.Type)
	}
	_ = conn.SetReadDeadline(time.Now().Add(signalingReadTimeout))
	conn.SetPingHandler(func(data string) error {
		_ = conn.SetReadDeadline(time.Now().Add(signalingReadTimeout))
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(signalingWriteTimeout))
	})
	go s.readLoop()
	return s, nil
}

func (s *SignalingClient) readLoop() {
	defer close(s.Messages)
	for {
		var env protocol.Envelope
		if err := s.conn.ReadJSON(&env); err != nil {
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				s.CloseCode = ce.Code
				log.Printf("Signaling connection closed by the server: %d %s", ce.Code, ce.Text)
			} else {
				log.Printf("Signaling connection lost: %v", err)
			}
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(signalingReadTimeout))
		s.Messages <- env
	}
}

// Send marshals payload and sends one message.
func (s *SignalingClient) Send(msgType, stream string, payload any) error {
	env, err := protocol.NewEnvelope(msgType, stream, payload)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", msgType, err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(signalingWriteTimeout))
	return s.conn.WriteJSON(env)
}

// Close closes the WebSocket connection.
func (s *SignalingClient) Close() error {
	return s.conn.Close()
}

func decode[T any](env protocol.Envelope) (T, error) {
	var v T
	err := json.Unmarshal(env.Payload, &v)
	return v, err
}
