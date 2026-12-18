package main

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"

	"github.com/gorilla/websocket"
)

// SignalMessage is the JSON envelope relayed by pi-signaling-server.
//
// Types used by this sender:
//   - "offer"     sender -> viewer, Data is an RTCSessionDescription
//   - "answer"    viewer -> sender, Data is an RTCSessionDescription
//   - "candidate" both directions, Data is an RTCIceCandidateInit
//   - "join"      server -> existing room members when a new peer joins
type SignalMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
	Room string          `json:"room,omitempty"`
}

// SignalingClient is a WebSocket connection to pi-signaling-server.
type SignalingClient struct {
	conn     *websocket.Conn
	room     string
	writeMu  sync.Mutex
	Messages chan SignalMessage // closed when the connection is lost
}

// DialSignaling connects to the signaling server and starts reading messages.
func DialSignaling(addr, room string) (*SignalingClient, error) {
	conn, _, err := websocket.DefaultDialer.Dial(addr, nil)
	if err != nil {
		return nil, err
	}
	s := &SignalingClient{conn: conn, room: room, Messages: make(chan SignalMessage, 64)}
	go s.readLoop()
	return s, nil
}

func (s *SignalingClient) readLoop() {
	defer close(s.Messages)
	for {
		var msg SignalMessage
		if err := s.conn.ReadJSON(&msg); err != nil {
			log.Printf("Signaling connection lost: %v", err)
			return
		}
		s.Messages <- msg
	}
}

// Send marshals data and sends it as a message of the given type.
func (s *SignalingClient) Send(msgType string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", msgType, err)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.WriteJSON(SignalMessage{Type: msgType, Data: raw, Room: s.room})
}

// Close closes the WebSocket connection.
func (s *SignalingClient) Close() error {
	return s.conn.Close()
}
