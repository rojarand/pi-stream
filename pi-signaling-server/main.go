package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

// Message types for signaling
type SignalMessage struct {
	Type string `json:"type"` // "offer", "answer", "candidate"
	Data any    `json:"data"`
	Room string `json:"room,omitempty"`
}

// Client represents a connected WebSocket client
type Client struct {
	conn *websocket.Conn
	room string
	send chan []byte
}

// SignalingServer manages WebSocket connections and message routing
type SignalingServer struct {
	clients  map[*Client]bool
	rooms    map[string]map[*Client]bool
	mutex    sync.RWMutex
	upgrader websocket.Upgrader
}

// NewSignalingServer creates a new signaling server
func NewSignalingServer() *SignalingServer {
	return &SignalingServer{
		clients: make(map[*Client]bool),
		rooms:   make(map[string]map[*Client]bool),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return true // Allow all origins for simplicity
			},
		},
	}
}

// handleWebSocket handles incoming WebSocket connections
func (s *SignalingServer) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	client := &Client{
		conn: conn,
		send: make(chan []byte, 256),
	}

	s.mutex.Lock()
	s.clients[client] = true
	s.mutex.Unlock()

	log.Printf("Client connected: %p", client)

	go s.writePump(client)
	go s.readPump(client)
}

// writePump sends messages to the client
func (s *SignalingServer) writePump(client *Client) {
	defer func() {
		client.conn.Close()
	}()

	for message := range client.send {
		if err := client.conn.WriteMessage(websocket.TextMessage, message); err != nil {
			log.Printf("Write error: %v", err)
			break
		}
	}
}

// readPump receives messages from the client
func (s *SignalingServer) readPump(client *Client) {
	defer func() {
		s.removeClient(client)
		client.conn.Close()
	}()

	for {
		_, message, err := client.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				log.Printf("Read error: %v", err)
			}
			break
		}

		var signalMsg SignalMessage
		if err := json.Unmarshal(message, &signalMsg); err != nil {
			log.Printf("JSON unmarshal error: %v", err)
			continue
		}

		s.routeMessage(client, &signalMsg)
	}
}

// routeMessage routes signaling messages to appropriate clients
func (s *SignalingServer) routeMessage(client *Client, msg *SignalMessage) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	if msg.Room != "" {
		// Room-based routing
		if roomClients, ok := s.rooms[msg.Room]; ok {
			for c := range roomClients {
				if c != client {
					data, _ := json.Marshal(msg)
					select {
					case c.send <- data:
					default:
						log.Printf("Failed to send message to client %p", c)
					}
				}
			}
		}
	} else {
		// Broadcast to all clients except sender
		for c := range s.clients {
			if c != client {
				data, _ := json.Marshal(msg)
				select {
				case c.send <- data:
				default:
					log.Printf("Failed to send message to client %p", c)
				}
			}
		}
	}
}

// joinRoom adds a client to a room
func (s *SignalingServer) joinRoom(client *Client, room string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if _, ok := s.rooms[room]; !ok {
		s.rooms[room] = make(map[*Client]bool)
	}
	s.rooms[room][client] = true
	client.room = room
	log.Printf("Client %p joined room: %s", client, room)
}

// removeClient removes a client from the server
func (s *SignalingServer) removeClient(client *Client) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	delete(s.clients, client)

	if client.room != "" {
		if roomClients, ok := s.rooms[client.room]; ok {
			// Tell remaining peers immediately so senders can release hardware
			// instead of waiting for WebRTC ICE failure detection.
			leaveMsg, _ := json.Marshal(SignalMessage{Type: "leave", Data: map[string]string{"status": "peer_left"}, Room: client.room})
			for peer := range roomClients {
				if peer != client {
					select {
					case peer.send <- leaveMsg:
					default:
						log.Printf("Failed to send leave message to client %p", peer)
					}
				}
			}
			delete(roomClients, client)
			if len(roomClients) == 0 {
				delete(s.rooms, client.room)
			}
		}
	}
	log.Printf("Client disconnected: %p", client)
}

// handleJoinRoom handles room join requests
func (s *SignalingServer) handleJoinRoom(w http.ResponseWriter, r *http.Request) {
	room := r.URL.Query().Get("room")
	if room == "" {
		http.Error(w, "room parameter required", http.StatusBadRequest)
		return
	}

	// Upgrade to WebSocket
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	client := &Client{
		conn: conn,
		send: make(chan []byte, 256),
	}

	s.mutex.Lock()
	s.clients[client] = true
	if _, ok := s.rooms[room]; !ok {
		s.rooms[room] = make(map[*Client]bool)
	}
	s.rooms[room][client] = true
	client.room = room

	// Notify existing clients in the room that a new peer has joined
	for c := range s.rooms[room] {
		if c != client {
			joinMsg, _ := json.Marshal(SignalMessage{Type: "join", Data: map[string]string{"status": "peer_joined"}, Room: room})
			select {
			case c.send <- joinMsg:
			default:
				log.Printf("Failed to send join message to client %p", c)
			}
		}
	}
	s.mutex.Unlock()

	log.Printf("Client %p joined room: %s", client, room)

	go s.writePump(client)
	go s.readPump(client)
}

func main() {
	addr := flag.String("addr", ":8080", "HTTP server address")
	flag.Parse()

	server := NewSignalingServer()

	http.HandleFunc("/ws", server.handleWebSocket)
	http.HandleFunc("/join", server.handleJoinRoom)

	log.Printf("Signaling server starting on %s", *addr)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
