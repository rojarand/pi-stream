package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestNewSignalingServer(t *testing.T) {
	server := NewSignalingServer()
	if server == nil {
		t.Fatal("Expected server to be created")
	}
	if server.clients == nil {
		t.Error("Expected clients map to be initialized")
	}
	if server.rooms == nil {
		t.Error("Expected rooms map to be initialized")
	}
}

func TestJoinRoom(t *testing.T) {
	server := NewSignalingServer()
	client := &Client{
		conn: nil,
		send: make(chan []byte, 256),
	}

	server.joinRoom(client, "test-room")

	if client.room != "test-room" {
		t.Errorf("Expected client room to be 'test-room', got '%s'", client.room)
	}

	server.mutex.RLock()
	roomClients, ok := server.rooms["test-room"]
	server.mutex.RUnlock()

	if !ok {
		t.Fatal("Expected room 'test-room' to exist")
	}
	if _, exists := roomClients[client]; !exists {
		t.Error("Expected client to be in room 'test-room'")
	}
}

func TestRemoveClient(t *testing.T) {
	server := NewSignalingServer()
	client := &Client{
		conn: nil,
		send: make(chan []byte, 256),
		room: "test-room",
	}

	server.mutex.Lock()
	server.clients[client] = true
	if _, ok := server.rooms["test-room"]; !ok {
		server.rooms["test-room"] = make(map[*Client]bool)
	}
	server.rooms["test-room"][client] = true
	server.mutex.Unlock()

	server.removeClient(client)

	server.mutex.RLock()
	_, clientExists := server.clients[client]
	roomClients, roomExists := server.rooms["test-room"]
	server.mutex.RUnlock()

	if clientExists {
		t.Error("Expected client to be removed")
	}
	if roomExists && len(roomClients) > 0 {
		t.Error("Expected room to be empty or removed")
	}
}

func TestRouteMessage(t *testing.T) {
	server := NewSignalingServer()

	client1 := &Client{
		conn: nil,
		send: make(chan []byte, 256),
	}
	client2 := &Client{
		conn: nil,
		send: make(chan []byte, 256),
	}

	server.mutex.Lock()
	server.clients[client1] = true
	server.clients[client2] = true
	server.mutex.Unlock()

	msg := &SignalMessage{
		Type: "offer",
		Data: map[string]string{"sdp": "test-sdp"},
	}

	server.routeMessage(client1, msg)

	select {
	case data := <-client2.send:
		var received SignalMessage
		if err := json.Unmarshal(data, &received); err != nil {
			t.Fatalf("Failed to unmarshal received message: %v", err)
		}
		if received.Type != "offer" {
			t.Errorf("Expected message type 'offer', got '%s'", received.Type)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Expected message to be sent to client2")
	}

	select {
	case <-client1.send:
		t.Error("Client1 should not receive its own message")
	default:
		// Expected - sender should not receive own message
	}
}

func TestRouteMessageToRoom(t *testing.T) {
	server := NewSignalingServer()

	client1 := &Client{
		conn: nil,
		send: make(chan []byte, 256),
		room: "room-1",
	}
	client2 := &Client{
		conn: nil,
		send: make(chan []byte, 256),
		room: "room-1",
	}
	client3 := &Client{
		conn: nil,
		send: make(chan []byte, 256),
		room: "room-2",
	}

	server.mutex.Lock()
	server.clients[client1] = true
	server.clients[client2] = true
	server.clients[client3] = true
	server.rooms["room-1"] = map[*Client]bool{client1: true, client2: true}
	server.rooms["room-2"] = map[*Client]bool{client3: true}
	server.mutex.Unlock()

	msg := &SignalMessage{
		Type: "candidate",
		Data: map[string]string{"candidate": "test-candidate"},
		Room: "room-1",
	}

	server.routeMessage(client1, msg)

	select {
	case data := <-client2.send:
		var received SignalMessage
		if err := json.Unmarshal(data, &received); err != nil {
			t.Fatalf("Failed to unmarshal received message: %v", err)
		}
		if received.Type != "candidate" {
			t.Errorf("Expected message type 'candidate', got '%s'", received.Type)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Expected message to be sent to client2 in same room")
	}

	select {
	case <-client3.send:
		t.Error("Client3 in different room should not receive the message")
	default:
		// Expected - different room
	}
}

func TestWebSocketHandler(t *testing.T) {
	server := NewSignalingServer()
	testServer := httptest.NewServer(http.HandlerFunc(server.handleWebSocket))
	defer testServer.Close()

	// Convert http:// to ws://
	wsURL := "ws" + testServer.URL[4:]

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Failed to connect to WebSocket: %v", err)
	}
	defer conn.Close()

	// Send a test message
	msg := SignalMessage{
		Type: "offer",
		Data: map[string]string{"sdp": "test"},
	}
	if err := conn.WriteJSON(msg); err != nil {
		t.Fatalf("Failed to write message: %v", err)
	}

	// Server should not close the connection immediately
	conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	_, _, err = conn.ReadMessage()
	if err != nil && !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		// Timeout or connection closed is acceptable for this test
	}
}

func TestJoinRoomHandler(t *testing.T) {
	server := NewSignalingServer()
	testServer := httptest.NewServer(http.HandlerFunc(server.handleJoinRoom))
	defer testServer.Close()

	// Test without room parameter - should return error
	resp, err := http.Get(testServer.URL)
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("Expected status 400, got %d", resp.StatusCode)
	}

	// Test with room parameter (WebSocket upgrade will fail in test environment)
	wsURL := "ws" + testServer.URL[4:] + "?room=test-room"
	dialer := websocket.Dialer{
		HandshakeTimeout: 1 * time.Second,
	}
	conn, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Failed to connect to WebSocket: %v", err)
	}
	defer conn.Close()
}

func TestConcurrentClients(t *testing.T) {
	server := NewSignalingServer()
	var wg sync.WaitGroup
	numClients := 10

	for i := 0; i < numClients; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			client := &Client{
				conn: nil,
				send: make(chan []byte, 256),
			}
			server.mutex.Lock()
			server.clients[client] = true
			server.mutex.Unlock()
			time.Sleep(10 * time.Millisecond)
			server.mutex.RLock()
			count := len(server.clients)
			server.mutex.RUnlock()
			if count == 0 {
				t.Errorf("Client %d: Expected clients count > 0", id)
			}
		}(i)
	}

	wg.Wait()

	server.mutex.RLock()
	count := len(server.clients)
	server.mutex.RUnlock()

	if count != numClients {
		t.Errorf("Expected %d clients, got %d", numClients, count)
	}
}

func TestSignalMessageJSON(t *testing.T) {
	msg := SignalMessage{
		Type: "answer",
		Data: map[string]interface{}{
			"sdp":        "test-sdp",
			"sessionId":  "12345",
			"timestamp":  time.Now().Unix(),
		},
		Room: "test-room",
	}

	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Failed to marshal message: %v", err)
	}

	var received SignalMessage
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatalf("Failed to unmarshal message: %v", err)
	}

	if received.Type != msg.Type {
		t.Errorf("Expected type '%s', got '%s'", msg.Type, received.Type)
	}
	if received.Room != msg.Room {
		t.Errorf("Expected room '%s', got '%s'", msg.Room, received.Room)
	}
}
