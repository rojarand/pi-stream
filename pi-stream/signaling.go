package main

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// SignalMessage matches the signaling server protocol
type SignalMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	Room string `json:"room,omitempty"`
}

// SignalingClient handles WebSocket connection to the signaling server
type SignalingClient struct {
	conn  *websocket.Conn
	room  string
	msgCh chan *SignalMessage
	done  chan struct{}
	mutex sync.Mutex // Protects concurrent writes to WebSocket
}

// NewSignalingClient creates a new signaling client
func NewSignalingClient(signalingURL, room string) (*SignalingClient, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		ReadBufferSize:   1024,
		WriteBufferSize:  1024,
	}

	url := signalingURL + "/join?room=" + room
	conn, _, err := dialer.Dial(url, http.Header{})
	if err != nil {
		return nil, err
	}

	sc := &SignalingClient{
		conn:  conn,
		room:  room,
		msgCh: make(chan *SignalMessage, 32),
		done:  make(chan struct{}),
	}

	go sc.readLoop()
	return sc, nil
}

// readLoop reads messages from the WebSocket connection
func (sc *SignalingClient) readLoop() {
	defer close(sc.msgCh)
	for {
		_, data, err := sc.conn.ReadMessage()
		if err != nil {
			select {
			case <-sc.done:
				// Channel was closed, exit gracefully
				return
			default:
				log.Printf("Signaling read error: %v", err)
				return
			}
		}

		var msg SignalMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			log.Printf("JSON unmarshal error: %v", err)
			continue
		}

		select {
		case sc.msgCh <- &msg:
		case <-sc.done:
			return
		}
	}
}

// Send sends a signaling message
func (sc *SignalingClient) Send(msg *SignalMessage) error {
	sc.mutex.Lock()
	defer sc.mutex.Unlock()
	
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return sc.conn.WriteMessage(websocket.TextMessage, data)
}

// Close closes the signaling client
func (sc *SignalingClient) Close() error {
	close(sc.done)
	return sc.conn.Close()
}