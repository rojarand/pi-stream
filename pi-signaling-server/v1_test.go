package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"

	"pi-common/auth"
	"pi-common/protocol"
)

type v1Env struct {
	t      *testing.T
	hub    *hub
	signer *auth.Signer
	srv    *httptest.Server
}

func newV1Env(t *testing.T) *v1Env {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(auth.NewVerifier(pub))
	h.helloTimeout = 300 * time.Millisecond
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+protocol.SignalingPath, h.ServeWS)
	mux.HandleFunc("POST "+protocol.RevokeMachinePathPrefix+"{id}/revoke", h.ServeRevoke)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &v1Env{t: t, hub: h, signer: auth.NewSigner(priv), srv: srv}
}

func (e *v1Env) token(c auth.Claims, lifetime time.Duration) string {
	e.t.Helper()
	tok, _, err := e.signer.Sign(c, []string{auth.AudienceSignaling}, lifetime)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (e *v1Env) viewerToken(account, session string) string {
	return e.token(auth.Claims{Type: auth.TypeAccess, SessionID: session, RegisteredClaims: jwt.RegisteredClaims{Subject: account}}, time.Minute)
}

func (e *v1Env) machineToken(machine, account string, lifetime time.Duration) string {
	return e.token(auth.Claims{Type: auth.TypeMachine, AccountID: account, RegisteredClaims: jwt.RegisteredClaims{Subject: machine}}, lifetime)
}

func (e *v1Env) grant(account, session, machine, camera string) string {
	return e.token(auth.Claims{Type: auth.TypeGrant, SessionID: session, MachineID: machine, CameraID: camera,
		RegisteredClaims: jwt.RegisteredClaims{Subject: account, ID: newTestUUID()}}, time.Minute)
}

var uuidCounter = 0

func newTestUUID() string {
	uuidCounter++
	return fmt.Sprintf("%08x-0000-4000-8000-000000000000", uuidCounter)
}

type client struct {
	t        *testing.T
	ws       *websocket.Conn
	incoming chan protocol.Envelope
	err      chan error
}

func (e *v1Env) dial() *client {
	e.t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.srv.URL, "http")+protocol.SignalingPath, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { ws.Close() })
	c := &client{t: e.t, ws: ws, incoming: make(chan protocol.Envelope, 64), err: make(chan error, 1)}
	// A gorilla connection is unusable after a read timeout, so a goroutine reads without
	// deadlines and the test waits on channels.
	go func() {
		for {
			var env protocol.Envelope
			if err := ws.ReadJSON(&env); err != nil {
				c.err <- err
				return
			}
			c.incoming <- env
		}
	}()
	return c
}

// connect dials and says hello; it returns after the welcome.
func (e *v1Env) connect(token string) *client {
	e.t.Helper()
	c := e.dial()
	c.send(protocol.TypeHello, "", protocol.Hello{Token: token, Client: protocol.ClientInfo{App: "test", Version: "1"}})
	c.expect(protocol.TypeWelcome)
	return c
}

func (c *client) send(msgType, streamID string, payload any) {
	c.t.Helper()
	env, err := protocol.NewEnvelope(msgType, streamID, payload)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := c.ws.WriteJSON(env); err != nil {
		c.t.Fatal(err)
	}
}

var errReadTimeout = errors.New("timeout")

func (c *client) read(timeout time.Duration) (protocol.Envelope, error) {
	select {
	case env := <-c.incoming:
		return env, nil
	case err := <-c.err:
		c.err <- err // keep reporting the terminal error
		return protocol.Envelope{}, err
	case <-time.After(timeout):
		return protocol.Envelope{}, errReadTimeout
	}
}

func (c *client) expect(msgType string) protocol.Envelope {
	c.t.Helper()
	env, err := c.read(2 * time.Second)
	if err != nil {
		c.t.Fatalf("waiting for %s: %v", msgType, err)
	}
	if env.Type != msgType {
		c.t.Fatalf("got %s %s, want %s", env.Type, env.Payload, msgType)
	}
	return env
}

func (c *client) expectNothing() {
	c.t.Helper()
	if env, err := c.read(150 * time.Millisecond); err == nil {
		c.t.Fatalf("unexpected message %s %s", env.Type, env.Payload)
	}
}

func (c *client) expectClose(code int) {
	c.t.Helper()
	for {
		_, err := c.read(2 * time.Second)
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != code {
			c.t.Fatalf("got %v, want close %d", err, code)
		}
		return
	}
}

func decodePayload[T any](t *testing.T, env protocol.Envelope) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(env.Payload, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

const (
	accA    = "a0000000-0000-4000-8000-000000000001"
	accB    = "b0000000-0000-4000-8000-000000000002"
	mach1   = "c0000000-0000-4000-8000-000000000003"
	camera1 = "d0000000-0000-4000-8000-000000000004"
	stream1 = "e0000000-0000-4000-8000-000000000005"
)

func TestV1StreamFlow(t *testing.T) {
	e := newV1Env(t)
	viewer := e.connect(e.viewerToken(accA, "s1"))
	presence := decodePayload[protocol.Presence](t, viewer.expect(protocol.TypePresence))
	if len(presence.Machines) != 0 {
		t.Fatalf("presence %+v", presence)
	}

	machine := e.connect(e.machineToken(mach1, accA, time.Minute))
	changed := decodePayload[protocol.MachinePresence](t, viewer.expect(protocol.TypePresenceChanged))
	if changed.MachineID != mach1 || !changed.Online {
		t.Fatalf("presence.changed %+v", changed)
	}

	// A second viewer of the same account gets the machine in its snapshot.
	viewer2 := e.connect(e.viewerToken(accA, "s2"))
	presence = decodePayload[protocol.Presence](t, viewer2.expect(protocol.TypePresence))
	if len(presence.Machines) != 1 || presence.Machines[0].MachineID != mach1 {
		t.Fatalf("presence %+v", presence)
	}

	// Stream start, offer, answer, candidates, end.
	viewer.send(protocol.TypeStreamStart, stream1, protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	start := machine.expect(protocol.TypeStreamStart)
	if start.Stream != stream1 || decodePayload[protocol.StreamStartMachine](t, start).CameraID != camera1 {
		t.Fatalf("machine stream.start %+v", start)
	}
	machine.send(protocol.TypeOffer, stream1, protocol.SDP{SDP: "offer"})
	if got := decodePayload[protocol.SDP](t, viewer.expect(protocol.TypeOffer)); got.SDP != "offer" {
		t.Fatalf("offer %+v", got)
	}
	viewer.send(protocol.TypeAnswer, stream1, protocol.SDP{SDP: "answer"})
	machine.expect(protocol.TypeAnswer)
	viewer.send(protocol.TypeCandidate, stream1, protocol.Candidate{Candidate: "c-v"})
	machine.expect(protocol.TypeCandidate)
	machine.send(protocol.TypeCandidate, stream1, protocol.Candidate{Candidate: "c-m"})
	viewer.expect(protocol.TypeCandidate)
	viewer2.expectNothing()

	// The other viewer cannot inject into the stream, and offers only come from the machine.
	viewer2.send(protocol.TypeAnswer, stream1, protocol.SDP{SDP: "evil"})
	viewer2.expect(protocol.TypeError)
	viewer.send(protocol.TypeOffer, stream1, protocol.SDP{SDP: "wrong way"})
	viewer.expect(protocol.TypeError)
	machine.expectNothing()

	// inventory.changed reaches the account's viewers with the machine ID.
	machine.send(protocol.TypeInventoryChanged, "", struct{}{})
	if got := decodePayload[protocol.InventoryChanged](t, viewer.expect(protocol.TypeInventoryChanged)); got.MachineID != mach1 {
		t.Fatalf("inventory.changed %+v", got)
	}
	viewer2.expect(protocol.TypeInventoryChanged)

	viewer.send(protocol.TypeStreamEnd, stream1, protocol.StreamEnd{Reason: protocol.ReasonStopped})
	if got := decodePayload[protocol.StreamEnd](t, machine.expect(protocol.TypeStreamEnd)); got.Reason != protocol.ReasonStopped {
		t.Fatalf("stream.end %+v", got)
	}
	machine.send(protocol.TypeCandidate, stream1, protocol.Candidate{Candidate: "late"})
	viewer.expectNothing()

	// The machine disconnecting is reported to the viewers.
	machine.ws.Close()
	if got := decodePayload[protocol.MachinePresence](t, viewer.expect(protocol.TypePresenceChanged)); got.Online {
		t.Fatalf("presence after disconnect %+v", got)
	}
}

func TestV1GrantChecks(t *testing.T) {
	e := newV1Env(t)
	viewer := e.connect(e.viewerToken(accA, "s1"))
	viewer.expect(protocol.TypePresence)
	other := e.connect(e.viewerToken(accB, "s9"))
	other.expect(protocol.TypePresence)
	machine := e.connect(e.machineToken(mach1, accA, time.Minute))
	viewer.expect(protocol.TypePresenceChanged)

	expectEnd := func(c *client, streamID, reason string) {
		t.Helper()
		env := c.expect(protocol.TypeStreamEnd)
		if env.Stream != streamID || decodePayload[protocol.StreamEnd](t, env).Reason != reason {
			t.Fatalf("stream.end %+v %s", env, env.Payload)
		}
	}

	// Grant of another account or another session, garbage, or an access token as grant.
	other.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000001", protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	expectEnd(other, "f0000000-0000-4000-8000-000000000001", protocol.ReasonUnauthorized)
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000002", protocol.StreamStartViewer{Grant: e.grant(accA, "other-session", mach1, camera1)})
	expectEnd(viewer, "f0000000-0000-4000-8000-000000000002", protocol.ReasonUnauthorized)
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000003", protocol.StreamStartViewer{Grant: e.viewerToken(accA, "s1")})
	expectEnd(viewer, "f0000000-0000-4000-8000-000000000003", protocol.ReasonUnauthorized)
	machine.expectNothing()

	// A grant works once.
	grant := e.grant(accA, "s1", mach1, camera1)
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000004", protocol.StreamStartViewer{Grant: grant})
	machine.expect(protocol.TypeStreamStart)
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000005", protocol.StreamStartViewer{Grant: grant})
	expectEnd(viewer, "f0000000-0000-4000-8000-000000000005", protocol.ReasonUnauthorized)

	// Duplicate and malformed stream IDs.
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000004", protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	viewer.expect(protocol.TypeError)
	viewer.send(protocol.TypeStreamStart, "not-a-uuid", protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	viewer.expect(protocol.TypeError)

	// Machine offline.
	machine.ws.Close()
	viewer.expect(protocol.TypePresenceChanged)
	viewer.send(protocol.TypeStreamStart, "f0000000-0000-4000-8000-000000000006", protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	expectEnd(viewer, "f0000000-0000-4000-8000-000000000006", protocol.ReasonMachineOffline)

	// Machines cannot start streams; unknown types get an error and the connection stays open.
	viewer.send("bogus", "", struct{}{})
	if got := decodePayload[protocol.Error](t, viewer.expect(protocol.TypeError)); got.Code != protocol.ErrUnknownType {
		t.Fatalf("error %+v", got)
	}
	viewer.send(protocol.TypeInventoryChanged, "", struct{}{})
	viewer.expect(protocol.TypeError)
}

func TestV1Authentication(t *testing.T) {
	e := newV1Env(t)

	// No hello within the timeout.
	silent := e.dial()
	silent.expectClose(protocol.CloseUnauthorized)

	// Wrong first message, bad token, invalid JSON.
	c := e.dial()
	c.send(protocol.TypeStreamStart, stream1, struct{}{})
	c.expectClose(protocol.CloseUnauthorized)
	c = e.dial()
	c.send(protocol.TypeHello, "", protocol.Hello{Token: "garbage"})
	c.expectClose(protocol.CloseUnauthorized)
	c = e.dial()
	grantAsHello := e.grant(accA, "s1", mach1, camera1)
	c.send(protocol.TypeHello, "", protocol.Hello{Token: grantAsHello})
	c.expectClose(protocol.CloseUnauthorized)
	viewer := e.connect(e.viewerToken(accA, "s1"))
	viewer.expect(protocol.TypePresence)
	_ = viewer.ws.WriteMessage(websocket.TextMessage, []byte("{not json"))
	viewer.expectClose(protocol.CloseInvalidMessage)

	// The token expires unless refreshed with auth; another identity's token is rejected.
	m := e.connect(e.machineToken(mach1, accA, 2*time.Second))
	time.Sleep(time.Second)
	m.send(protocol.TypeAuth, "", protocol.Auth{Token: e.machineToken(mach1, accA, 3*time.Second)})
	time.Sleep(1500 * time.Millisecond)
	m.send(protocol.TypeInventoryChanged, "", struct{}{}) // still open after the first token's expiry
	m.expectClose(protocol.CloseTokenExpired)

	m2 := e.connect(e.machineToken(mach1, accA, time.Minute))
	m2.send(protocol.TypeAuth, "", protocol.Auth{Token: e.machineToken("c0000000-0000-4000-8000-000000000099", accA, time.Minute)})
	m2.expectClose(protocol.CloseUnauthorized)
}

func TestV1Revoke(t *testing.T) {
	e := newV1Env(t)
	viewer := e.connect(e.viewerToken(accA, "s1"))
	viewer.expect(protocol.TypePresence)
	machine := e.connect(e.machineToken(mach1, accA, time.Minute))
	viewer.expect(protocol.TypePresenceChanged)

	revoke := func(token string) int {
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+protocol.RevokeMachinePathPrefix+mach1+"/revoke", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := revoke(""); code != http.StatusUnauthorized {
		t.Fatalf("revoke without token: %d", code)
	}
	if code := revoke(e.viewerToken(accA, "s1")); code != http.StatusUnauthorized {
		t.Fatalf("revoke with an access token: %d", code)
	}
	service := e.token(auth.Claims{Type: auth.TypeService, RegisteredClaims: jwt.RegisteredClaims{Subject: auth.Issuer}}, time.Minute)
	if code := revoke(service); code != http.StatusNoContent {
		t.Fatalf("revoke: %d", code)
	}
	machine.expectClose(protocol.CloseRevoked)
	if got := decodePayload[protocol.MachinePresence](t, viewer.expect(protocol.TypePresenceChanged)); got.Online {
		t.Fatalf("presence after revoke %+v", got)
	}

	// A still-valid machine token cannot reconnect.
	again := e.dial()
	again.send(protocol.TypeHello, "", protocol.Hello{Token: e.machineToken(mach1, accA, time.Minute)})
	again.expectClose(protocol.CloseRevoked)
}

func TestV1NewMachineConnectionReplacesOld(t *testing.T) {
	e := newV1Env(t)
	first := e.connect(e.machineToken(mach1, accA, time.Minute))
	viewer := e.connect(e.viewerToken(accA, "s1"))
	viewer.expect(protocol.TypePresence)
	second := e.connect(e.machineToken(mach1, accA, time.Minute))
	first.expectClose(websocket.CloseNormalClosure)
	viewer.expect(protocol.TypePresenceChanged) // online (second)
	viewer.expectNothing()                      // the replaced connection does not report offline

	viewer.send(protocol.TypeStreamStart, stream1, protocol.StreamStartViewer{Grant: e.grant(accA, "s1", mach1, camera1)})
	second.expect(protocol.TypeStreamStart)
}
