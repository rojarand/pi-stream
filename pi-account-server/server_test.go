package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"pi-common/auth"
	"pi-common/protocol"
)

type testEnv struct {
	t        *testing.T
	srv      *server
	http     *httptest.Server
	verifier *auth.Verifier
	clock    *testClock
	revoked  chan string
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestEnv(t *testing.T, store func(now func() time.Time) Store) *testEnv {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clock := &testClock{now: time.Now()}
	verifier := auth.NewVerifier(pub)
	revoked := make(chan string, 4)
	signaling := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := verifier.Verify(bearer(r), auth.TypeService, auth.AudienceSignaling); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, protocol.RevokeMachinePathPrefix), "/revoke")
		revoked <- id
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(signaling.Close)
	signer := auth.NewSigner(priv)
	srv := newServer(Config{
		Store:                store(clock.Now),
		Signer:               signer,
		Verifier:             verifier,
		SignalingURL:         "ws://signal.test/v1/ws",
		SignalingInternalURL: signaling.URL,
		STUNURLs:             []string{"stun:stun.test:3478"},
		TURNURLs:             []string{"turn:turn.test:3478"},
		TURNSecret:           "turn-secret",
		Now:                  clock.Now,
	})
	h := httptest.NewServer(srv.routes())
	t.Cleanup(h.Close)
	return &testEnv{t: t, srv: srv, http: h, verifier: verifier, clock: clock, revoked: revoked}
}

// call performs a request and decodes a JSON response into out (if not nil).
func (e *testEnv) call(method, path, token string, body, out any) int {
	e.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.http.URL+path, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func (e *testEnv) expect(want int, method, path, token string, body, out any) {
	e.t.Helper()
	if got := e.call(method, path, token, body, out); got != want {
		e.t.Fatalf("%s %s: status %d, want %d", method, path, got, want)
	}
}

func (e *testEnv) signUp(email string) protocol.SessionResponse {
	e.t.Helper()
	e.expect(http.StatusCreated, "POST", "/v1/accounts", "", protocol.RegisterRequest{Email: email, Password: "correct horse battery"}, nil)
	var ses protocol.SessionResponse
	e.expect(http.StatusOK, "POST", "/v1/sessions", "", protocol.SignInRequest{Email: strings.ToUpper(email), Password: "correct horse battery"}, &ses)
	return ses
}

func (e *testEnv) pairMachine(access, name string) protocol.PairResponse {
	e.t.Helper()
	var code protocol.PairingCodeResponse
	e.expect(http.StatusCreated, "POST", "/v1/pairing-codes", access, nil, &code)
	var paired protocol.PairResponse
	e.expect(http.StatusCreated, "POST", "/v1/machines/pair", "", protocol.PairRequest{Code: strings.ToLower(code.Code), Name: name}, &paired)
	return paired
}

func TestAPIWithMemoryStore(t *testing.T) {
	runAPIFlow(t, newTestEnv(t, func(now func() time.Time) Store { return newMemoryStore(now) }))
}

// TestAPIWithPostgres runs the same flow against a real database. It needs
// PISTREAM_TEST_DATABASE_URL (spec section 13.1: database tests run on RP1).
func TestAPIWithPostgres(t *testing.T) {
	url := os.Getenv("PISTREAM_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PISTREAM_TEST_DATABASE_URL not set")
	}
	store, err := openPostgres(t.Context(), url, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(t.Context(), `TRUNCATE accounts, machines, cameras, sessions CASCADE`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	// The database clock is real time, so the flow only advances the test clock where the
	// database is not involved.
	runAPIFlow(t, newTestEnv(t, func(func() time.Time) Store { return store }))
}

func runAPIFlow(t *testing.T, e *testEnv) {
	alice := e.signUp("alice@example.com")
	if alice.SignalingURL != "ws://signal.test/v1/ws" || alice.RefreshToken == "" {
		t.Fatalf("session response %+v", alice)
	}
	access, err := e.verifier.Verify(alice.AccessToken, auth.TypeAccess, auth.AudienceSignaling)
	if err != nil || access.Subject != alice.AccountID || access.SessionID == "" {
		t.Fatalf("access token %+v %v", access, err)
	}

	// Duplicate registration, wrong password, invalid input.
	e.expect(http.StatusConflict, "POST", "/v1/accounts", "", protocol.RegisterRequest{Email: "ALICE@example.com", Password: "another password"}, nil)
	e.expect(http.StatusUnauthorized, "POST", "/v1/sessions", "", protocol.SignInRequest{Email: "alice@example.com", Password: "wrong password"}, nil)
	e.expect(http.StatusUnauthorized, "POST", "/v1/sessions", "", protocol.SignInRequest{Email: "nobody@example.com", Password: "whatever123"}, nil)
	e.expect(http.StatusBadRequest, "POST", "/v1/accounts", "", protocol.RegisterRequest{Email: "bob@example.com", Password: "short"}, nil)
	e.expect(http.StatusBadRequest, "POST", "/v1/accounts", "", protocol.RegisterRequest{Email: "not-an-email", Password: "long enough password"}, nil)
	e.expect(http.StatusUnauthorized, "GET", "/v1/machines", "", nil, nil)
	e.expect(http.StatusUnauthorized, "GET", "/v1/machines", "garbage", nil, nil)

	var list protocol.MachinesResponse
	e.expect(http.StatusOK, "GET", "/v1/machines", alice.AccessToken, nil, &list)
	if len(list.Machines) != 0 {
		t.Fatalf("new account has machines: %+v", list)
	}

	// Pairing: the code is single-use.
	var code protocol.PairingCodeResponse
	e.expect(http.StatusCreated, "POST", "/v1/pairing-codes", alice.AccessToken, nil, &code)
	if len(code.Code) != 9 || code.Code[4] != '-' {
		t.Fatalf("pairing code %q", code.Code)
	}
	var paired protocol.PairResponse
	e.expect(http.StatusCreated, "POST", "/v1/machines/pair", "", protocol.PairRequest{Code: code.Code, Name: "  Living room Pi "}, &paired)
	e.expect(http.StatusUnauthorized, "POST", "/v1/machines/pair", "", protocol.PairRequest{Code: code.Code, Name: "Second"}, nil)
	if !strings.HasPrefix(paired.Credential, credentialPrefix) {
		t.Fatalf("credential %q", paired.Credential)
	}

	// Machine token and camera inventory.
	e.expect(http.StatusUnauthorized, "POST", "/v1/machine/token", "pm1_wrong", nil, nil)
	var mt protocol.MachineTokenResponse
	e.expect(http.StatusOK, "POST", "/v1/machine/token", paired.Credential, nil, &mt)
	machineClaims, err := e.verifier.Verify(mt.Token, auth.TypeMachine, auth.AudienceSignaling)
	if err != nil || machineClaims.Subject != paired.MachineID || machineClaims.AccountID != alice.AccountID {
		t.Fatalf("machine token %+v %v", machineClaims, err)
	}
	if mt.SignalingURL == "" || len(mt.ICEServers) != 2 || mt.ICEServers[1].Username == "" {
		t.Fatalf("machine token response %+v", mt)
	}
	e.expect(http.StatusUnauthorized, "PUT", "/v1/machine/cameras", alice.AccessToken, protocol.CameraReport{}, nil)
	var report protocol.CameraReportResponse
	e.expect(http.StatusOK, "PUT", "/v1/machine/cameras", mt.Token, protocol.CameraReport{Cameras: []protocol.ReportedCamera{
		{DeviceID: "platform:bcm2835-v4l2-0", Name: "mmal service 16.1"},
		{DeviceID: "usb-0000:01:00.0-1", Name: ""},
	}}, &report)
	if len(report.Cameras) != 2 {
		t.Fatalf("camera report %+v", report)
	}
	cameraID := ""
	for _, c := range report.Cameras {
		if c.DeviceID == "platform:bcm2835-v4l2-0" {
			cameraID = c.ID
		}
		if c.DeviceID == "usb-0000:01:00.0-1" && c.Name != "Camera" {
			t.Fatalf("unnamed camera got %q", c.Name)
		}
	}
	e.expect(http.StatusBadRequest, "PUT", "/v1/machine/cameras", mt.Token, protocol.CameraReport{Cameras: []protocol.ReportedCamera{{DeviceID: "a"}, {DeviceID: "a"}}}, nil)

	// Rename camera and machine; the owner's camera name survives later reports.
	e.expect(http.StatusNoContent, "PATCH", "/v1/cameras/"+cameraID, alice.AccessToken, protocol.RenameRequest{Name: "Kitchen"}, nil)
	e.expect(http.StatusNoContent, "PATCH", "/v1/machines/"+paired.MachineID, alice.AccessToken, protocol.RenameRequest{Name: "RP1"}, nil)
	e.expect(http.StatusBadRequest, "PATCH", "/v1/machines/"+paired.MachineID, alice.AccessToken, protocol.RenameRequest{Name: "   "}, nil)
	e.expect(http.StatusNotFound, "PATCH", "/v1/machines/not-a-uuid", alice.AccessToken, protocol.RenameRequest{Name: "x"}, nil)
	e.expect(http.StatusOK, "PUT", "/v1/machine/cameras", mt.Token, protocol.CameraReport{Cameras: []protocol.ReportedCamera{
		{DeviceID: "platform:bcm2835-v4l2-0", Name: "mmal service 16.1"},
	}}, &report)
	e.expect(http.StatusOK, "GET", "/v1/machines", alice.AccessToken, nil, &list)
	if len(list.Machines) != 1 || list.Machines[0].Name != "RP1" || len(list.Machines[0].Cameras) != 2 {
		t.Fatalf("machines %+v", list)
	}
	for _, c := range list.Machines[0].Cameras {
		switch c.DeviceID {
		case "platform:bcm2835-v4l2-0":
			if c.Name != "Kitchen" || c.Status != protocol.CameraAvailable {
				t.Fatalf("camera %+v", c)
			}
		default:
			if c.Status != protocol.CameraUnavailable {
				t.Fatalf("missing camera not unavailable: %+v", c)
			}
		}
	}

	// Stream grants: own available camera only.
	var grant protocol.StreamGrantResponse
	e.expect(http.StatusCreated, "POST", "/v1/stream-grants", alice.AccessToken, protocol.StreamGrantRequest{MachineID: paired.MachineID, CameraID: cameraID}, &grant)
	g, err := e.verifier.Verify(grant.Grant, auth.TypeGrant, auth.AudienceSignaling)
	if err != nil || g.Subject != alice.AccountID || g.SessionID != access.SessionID || g.MachineID != paired.MachineID || g.CameraID != cameraID || g.ID == "" {
		t.Fatalf("grant %+v %v", g, err)
	}
	if _, err := e.verifier.Verify(grant.Grant, auth.TypeGrant, auth.AudienceAccount); err == nil {
		t.Fatal("grant accepted by the account server audience")
	}
	if len(grant.ICEServers) != 2 || grant.ICEServers[1].Credential == "" {
		t.Fatalf("grant ICE servers %+v", grant.ICEServers)
	}
	for _, c := range list.Machines[0].Cameras {
		if c.Status == protocol.CameraUnavailable {
			e.expect(http.StatusConflict, "POST", "/v1/stream-grants", alice.AccessToken, protocol.StreamGrantRequest{MachineID: paired.MachineID, CameraID: c.ID}, nil)
		}
	}

	// Another account sees nothing of Alice's.
	bob := e.signUp("bob@example.com")
	e.expect(http.StatusOK, "GET", "/v1/machines", bob.AccessToken, nil, &list)
	if len(list.Machines) != 0 {
		t.Fatalf("bob sees %+v", list)
	}
	e.expect(http.StatusNotFound, "POST", "/v1/stream-grants", bob.AccessToken, protocol.StreamGrantRequest{MachineID: paired.MachineID, CameraID: cameraID}, nil)
	e.expect(http.StatusNotFound, "PATCH", "/v1/cameras/"+cameraID, bob.AccessToken, protocol.RenameRequest{Name: "Mine"}, nil)
	e.expect(http.StatusNotFound, "DELETE", "/v1/machines/"+paired.MachineID, bob.AccessToken, nil, nil)

	// Refresh rotates the token; presenting the old one again revokes the session.
	var refreshed protocol.SessionResponse
	e.expect(http.StatusOK, "POST", "/v1/sessions/refresh", "", protocol.RefreshRequest{RefreshToken: alice.RefreshToken}, &refreshed)
	if refreshed.RefreshToken == alice.RefreshToken || refreshed.AccountID != alice.AccountID || refreshed.Email != "alice@example.com" {
		t.Fatalf("refresh %+v", refreshed)
	}
	e.expect(http.StatusUnauthorized, "POST", "/v1/sessions/refresh", "", protocol.RefreshRequest{RefreshToken: alice.RefreshToken}, nil)
	e.expect(http.StatusUnauthorized, "POST", "/v1/sessions/refresh", "", protocol.RefreshRequest{RefreshToken: refreshed.RefreshToken}, nil)

	// Sign-out ends the session.
	alice2 := e.signUp2("alice@example.com")
	e.expect(http.StatusNoContent, "DELETE", "/v1/sessions/current", alice2.AccessToken, nil, nil)
	e.expect(http.StatusUnauthorized, "POST", "/v1/sessions/refresh", "", protocol.RefreshRequest{RefreshToken: alice2.RefreshToken}, nil)

	// Removing the machine revokes it on the signaling server and invalidates its credential.
	e.expect(http.StatusNoContent, "DELETE", "/v1/machines/"+paired.MachineID, alice2.AccessToken, nil, nil)
	select {
	case id := <-e.revoked:
		if id != paired.MachineID {
			t.Fatalf("revoked %q", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("signaling revoke not called")
	}
	e.expect(http.StatusUnauthorized, "POST", "/v1/machine/token", paired.Credential, nil, nil)
	e.expect(http.StatusUnauthorized, "PUT", "/v1/machine/cameras", mt.Token, protocol.CameraReport{}, nil)
	e.expect(http.StatusOK, "GET", "/v1/machines", alice2.AccessToken, nil, &list)
	if len(list.Machines) != 0 {
		t.Fatalf("removed machine still listed: %+v", list)
	}
}

// signUp2 signs in to an existing account.
func (e *testEnv) signUp2(email string) protocol.SessionResponse {
	e.t.Helper()
	var ses protocol.SessionResponse
	e.expect(http.StatusOK, "POST", "/v1/sessions", "", protocol.SignInRequest{Email: email, Password: "correct horse battery"}, &ses)
	return ses
}

func TestPairingCodesExpire(t *testing.T) {
	e := newTestEnv(t, func(now func() time.Time) Store { return newMemoryStore(now) })
	ses := e.signUp("carol@example.com")
	var code protocol.PairingCodeResponse
	e.expect(http.StatusCreated, "POST", "/v1/pairing-codes", ses.AccessToken, nil, &code)
	e.clock.Advance(pairingCodeLifetime)
	e.expect(http.StatusUnauthorized, "POST", "/v1/machines/pair", "", protocol.PairRequest{Code: code.Code, Name: "Late"}, nil)
}

func TestRateLimits(t *testing.T) {
	e := newTestEnv(t, func(now func() time.Time) Store { return newMemoryStore(now) })
	limited := false
	for i := 0; i < 25; i++ {
		if e.call("POST", "/v1/machines/pair", "", protocol.PairRequest{Code: fmt.Sprintf("WRONG%03d", i), Name: "x"}, nil) == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("pairing attempts were not rate-limited")
	}
	e.clock.Advance(time.Minute)
	e.expect(http.StatusUnauthorized, "POST", "/v1/machines/pair", "", protocol.PairRequest{Code: "WRONG", Name: "x"}, nil)
}

func TestCORSPreflight(t *testing.T) {
	e := newTestEnv(t, func(now func() time.Time) Store { return newMemoryStore(now) })
	req, _ := http.NewRequest(http.MethodOptions, e.http.URL+"/v1/sessions", nil)
	req.Header.Set("Origin", "http://localhost:8081")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("preflight %d %v", resp.StatusCode, resp.Header)
	}
}

func TestPasswordHashing(t *testing.T) {
	h, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("hash %q", h)
	}
	if !verifyPassword("correct horse battery", h) || verifyPassword("wrong", h) || verifyPassword("x", "garbage") {
		t.Fatal("verifyPassword")
	}
}

func TestTURNCredentials(t *testing.T) {
	now := time.Unix(1700000000, 0)
	user, cred := turnCredentials("secret", "acc", now, time.Hour)
	// echo -n "1700003600:acc" | openssl dgst -sha1 -hmac secret -binary | base64
	if user != "1700003600:acc" || cred != "5jOYn9OVYOgvTHG/8xWr7hStNQk=" {
		t.Fatalf("got %s %s", user, cred)
	}
}

func TestNormalizePairingCode(t *testing.T) {
	if got := normalizePairingCode(" abcd-efgh "); got != "ABCDEFGH" {
		t.Fatalf("got %q", got)
	}
}
