package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"pi-common/protocol"
)

func TestCredentialRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if _, err := loadCredential(dir); err == nil {
		t.Fatal("credential found in an empty directory")
	}
	want := credential{MachineID: "m1", Credential: "pm1_secret"}
	if err := saveCredential(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadCredential(dir)
	if err != nil || got != want {
		t.Fatalf("got %+v %v", got, err)
	}
	info, err := os.Stat(credentialPath(dir))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode %v %v", info.Mode(), err)
	}
}

// fakeBackend is a minimal pi-account-server plus pi-signaling-server for the streamer.
type fakeBackend struct {
	t        *testing.T
	account  *httptest.Server
	signal   *httptest.Server
	mu       sync.Mutex
	tokens   int
	reports  [][]protocol.ReportedCamera
	revoked  bool
	tokenTTL time.Duration
	conns    chan *websocket.Conn
	hellos   chan protocol.Hello
}

func newFakeBackend(t *testing.T) *fakeBackend {
	b := &fakeBackend{t: t, tokenTTL: 15 * time.Minute, conns: make(chan *websocket.Conn, 4), hellos: make(chan protocol.Hello, 4)}
	upgrader := websocket.Upgrader{}
	b.signal = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		var hello protocol.Envelope
		if err := ws.ReadJSON(&hello); err != nil || hello.Type != protocol.TypeHello {
			ws.Close()
			return
		}
		var p protocol.Hello
		_ = json.Unmarshal(hello.Payload, &p)
		b.hellos <- p
		env, _ := protocol.NewEnvelope(protocol.TypeWelcome, "", protocol.Welcome{Role: protocol.RoleMachine, ID: "m1"})
		_ = ws.WriteJSON(env)
		b.conns <- ws
	}))
	t.Cleanup(b.signal.Close)
	b.account = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machines/pair":
			var req protocol.PairRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Code != "ABCD-EFGH" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: "invalid_code", Message: "the pairing code is wrong or expired"})
				return
			}
			_ = json.NewEncoder(w).Encode(protocol.PairResponse{MachineID: "m1", Credential: "pm1_secret"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/machine/token":
			if b.revoked || r.Header.Get("Authorization") != "Bearer pm1_secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			b.tokens++
			_ = json.NewEncoder(w).Encode(protocol.MachineTokenResponse{
				MachineID: "m1", Token: "machine-token-" + itoa(b.tokens), ExpiresAt: time.Now().Add(b.tokenTTL),
				SignalingURL: "ws" + strings.TrimPrefix(b.signal.URL, "http") + "/v1/ws",
				ICEServers:   []protocol.ICEServer{{URLs: []string{"stun:stun.test:3478"}}},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/v1/machine/cameras":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer machine-token-") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req protocol.CameraReport
			_ = json.NewDecoder(r.Body).Decode(&req)
			b.reports = append(b.reports, req.Cameras)
			_ = json.NewEncoder(w).Encode(protocol.CameraReportResponse{Cameras: []protocol.Camera{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(b.account.Close)
	return b
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func readEnvelope(t *testing.T, ws *websocket.Conn) protocol.Envelope {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var env protocol.Envelope
	if err := ws.ReadJSON(&env); err != nil {
		t.Fatalf("read: %v", err)
	}
	return env
}

func TestPairCommandFlow(t *testing.T) {
	b := newFakeBackend(t)
	client := newAccountClient(b.account.URL + "/")
	if _, err := client.Pair(t.Context(), "WRONG", "pi"); err == nil || !strings.Contains(err.Error(), "wrong or expired") {
		t.Fatalf("wrong code: %v", err)
	}
	resp, err := client.Pair(t.Context(), "ABCD-EFGH", "pi")
	if err != nil || resp.Credential != "pm1_secret" {
		t.Fatalf("pair: %+v %v", resp, err)
	}
	if _, err := client.MachineToken(t.Context(), "pm1_other"); !errors.Is(err, errCredentialRejected) {
		t.Fatalf("wrong credential: %v", err)
	}
}

func TestStreamerConnectsAndHandlesStreams(t *testing.T) {
	minTokenRefreshDelay = 200 * time.Millisecond
	t.Cleanup(func() { minTokenRefreshDelay = 10 * time.Second })
	b := newFakeBackend(t)
	b.tokenTTL = 300 * time.Millisecond

	api, err := newAPI()
	if err != nil {
		t.Fatal(err)
	}
	s := newStreamer(streamerConfig{AccountURL: b.account.URL, MaxSessions: 0, Version: "test"}, api, credential{MachineID: "m1", Credential: "pm1_secret"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go s.run(ctx)

	hello := <-b.hellos
	if hello.Token != "machine-token-1" || hello.Client.App != "pi-streamer" {
		t.Fatalf("hello %+v", hello)
	}
	ws := <-b.conns
	defer ws.Close()

	// The token is refreshed and sent over the open connection.
	env := readEnvelope(t, ws)
	if env.Type != protocol.TypeAuth {
		t.Fatalf("got %s, want auth", env.Type)
	}
	var auth protocol.Auth
	_ = json.Unmarshal(env.Payload, &auth)
	if auth.Token != "machine-token-2" {
		t.Fatalf("auth token %q", auth.Token)
	}

	// Unknown camera: stream.end camera_unavailable.
	start, _ := protocol.NewEnvelope(protocol.TypeStreamStart, "e0000000-0000-4000-8000-000000000001", protocol.StreamStartMachine{CameraID: "unknown"})
	_ = ws.WriteJSON(start)
	for {
		env = readEnvelope(t, ws)
		if env.Type != protocol.TypeAuth {
			break
		}
	}
	var end protocol.StreamEnd
	_ = json.Unmarshal(env.Payload, &end)
	if env.Type != protocol.TypeStreamEnd || env.Stream != "e0000000-0000-4000-8000-000000000001" || end.Reason != protocol.ReasonCameraUnavailable {
		t.Fatalf("got %s %s %+v", env.Type, env.Stream, end)
	}

	b.mu.Lock()
	if len(b.reports) == 0 {
		t.Fatal("cameras were not reported")
	}
	b.mu.Unlock()

	// A busy machine (max sessions reached) rejects streams for known cameras.
	done := make(chan struct{})
	s.post(func() {
		s.cameras["cam1"] = discoveredCamera{DeviceID: "bus:test", Path: "/dev/null-camera"}
		close(done)
	})
	<-done
	start, _ = protocol.NewEnvelope(protocol.TypeStreamStart, "e0000000-0000-4000-8000-000000000002", protocol.StreamStartMachine{CameraID: "cam1"})
	_ = ws.WriteJSON(start)
	for {
		env = readEnvelope(t, ws)
		if env.Type != protocol.TypeAuth {
			break
		}
	}
	_ = json.Unmarshal(env.Payload, &end)
	if env.Type != protocol.TypeStreamEnd || end.Reason != protocol.ReasonBusy {
		t.Fatalf("got %s %+v", env.Type, end)
	}
}

func TestStreamerStopsRetryingFastWhenRevoked(t *testing.T) {
	b := newFakeBackend(t)
	api, _ := newAPI()
	s := newStreamer(streamerConfig{AccountURL: b.account.URL, MaxSessions: 4, Version: "test"}, api, credential{MachineID: "m1", Credential: "pm1_secret"})
	<-func() chan struct{} {
		c := make(chan struct{})
		go func() {
			defer close(c)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			errc := make(chan error, 1)
			go func() { errc <- s.connectAndServe(ctx) }()
			ws := <-b.conns
			_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(protocol.CloseRevoked, "machine revoked"))
			if err := <-errc; !errors.Is(err, errCredentialRejected) {
				t.Errorf("connectAndServe after revoke: %v", err)
			}
		}()
		return c
	}()
	b.mu.Lock()
	b.revoked = true
	b.mu.Unlock()
	if err := s.refreshToken(t.Context()); !errors.Is(err, errCredentialRejected) {
		t.Fatalf("token after removal: %v", err)
	}
}

func TestDefaultCameraName(t *testing.T) {
	for _, c := range []struct{ card, bus, want string }{
		{"mmal service 16.1", "platform:bcm2835_v4l2-0", "Raspberry Pi camera"},
		{" HD Pro Webcam C920 ", "usb-0000:01:00.0-1.2", "HD Pro Webcam C920"},
		{"", "usb-1", "Camera"},
	} {
		if got := defaultCameraName(c.card, c.bus); got != c.want {
			t.Errorf("defaultCameraName(%q, %q) = %q, want %q", c.card, c.bus, got, c.want)
		}
	}
}

func TestWaitForNewCredentialReturnsWhenRepaired(t *testing.T) {
	dir := t.TempDir()
	old := credential{MachineID: "m1", Credential: "pm1_old"}
	if err := saveCredential(dir, old); err != nil {
		t.Fatal(err)
	}
	api, _ := newAPI()
	s := newStreamer(streamerConfig{StateDir: dir}, api, old)
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = saveCredential(dir, credential{MachineID: "m2", Credential: "pm1_new"})
	}()
	start := time.Now()
	s.waitForNewCredential(t.Context(), time.Minute)
	if s.cred.MachineID != "m2" || time.Since(start) > 10*time.Second {
		t.Fatalf("credential %+v after %s", s.cred, time.Since(start))
	}
}
