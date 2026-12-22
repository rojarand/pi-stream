package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"pi-common/auth"
	"pi-common/protocol"
)

const (
	refreshTokenLifetime = 30 * 24 * time.Hour
	turnCredentialTTL    = time.Hour
	maxRequestBytes      = 16 * 1024
	refreshTokenPrefix   = "pr1_"
	credentialPrefix     = "pm1_"
)

// Config holds everything the HTTP API needs.
type Config struct {
	Store    Store
	Signer   *auth.Signer
	Verifier *auth.Verifier
	// SignalingURL is the public WebSocket URL handed to viewers and streamers.
	SignalingURL string
	// SignalingInternalURL is the base URL for internal calls (machine revocation).
	SignalingInternalURL string
	STUNURLs             []string
	TURNURLs             []string
	TURNSecret           string
	// TrustProxy takes the client address from X-Forwarded-For for requests from loopback.
	TrustProxy bool
	Now        func() time.Time
	HTTPClient *http.Client
}

type server struct {
	cfg            Config
	pairing        *pairingCodes
	authLimiter    *rateLimiter // register, sign-in, pairing: per client address
	refreshLimiter *rateLimiter // refresh, machine token: per client address
	pairFailures   *rateLimiter // failed pairing redemptions, all clients together
	hashSlots      chan struct{}
}

func newServer(cfg Config) *server {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 3 * time.Second}
	}
	return &server{
		cfg:            cfg,
		pairing:        newPairingCodes(cfg.Now),
		authLimiter:    newRateLimiter(20, time.Minute, cfg.Now),
		refreshLimiter: newRateLimiter(60, time.Minute, cfg.Now),
		pairFailures:   newRateLimiter(30, time.Minute, cfg.Now),
		// Argon2id needs 19 MiB and a full core: hash one password at a time.
		hashSlots: make(chan struct{}, 1),
	}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	mux.HandleFunc("POST /v1/accounts", s.limited(s.authLimiter, s.register))
	mux.HandleFunc("POST /v1/sessions", s.limited(s.authLimiter, s.signIn))
	mux.HandleFunc("POST /v1/sessions/refresh", s.limited(s.refreshLimiter, s.refresh))
	mux.HandleFunc("DELETE /v1/sessions/current", s.viewer(s.signOut))

	mux.HandleFunc("GET /v1/machines", s.viewer(s.listMachines))
	mux.HandleFunc("PATCH /v1/machines/{id}", s.viewer(s.renameMachine))
	mux.HandleFunc("DELETE /v1/machines/{id}", s.viewer(s.deleteMachine))
	mux.HandleFunc("PATCH /v1/cameras/{id}", s.viewer(s.renameCamera))
	mux.HandleFunc("POST /v1/pairing-codes", s.viewer(s.createPairingCode))
	mux.HandleFunc("POST /v1/stream-grants", s.viewer(s.createStreamGrant))

	mux.HandleFunc("POST /v1/machines/pair", s.limited(s.authLimiter, s.pair))
	mux.HandleFunc("POST /v1/machine/token", s.limited(s.refreshLimiter, s.machineToken))
	mux.HandleFunc("PUT /v1/machine/cameras", s.machine(s.reportCameras))
	return cors(mux)
}

// cors allows browser clients from any origin. The API uses bearer tokens, never cookies, so a
// foreign origin gains nothing without a token.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
		h.Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- helpers ---

type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) Error() string { return e.message }

func fail(status int, code, message string) *apiError {
	return &apiError{status: status, code: code, message: message}
}

var (
	errUnauthorized = fail(http.StatusUnauthorized, "unauthorized", "missing or invalid credentials")
	errMachineGone  = fail(http.StatusNotFound, "not_found", "machine not found")
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	var e *apiError
	if !errors.As(err, &e) {
		logf("%s %s: internal error: %v", r.Method, r.URL.Path, err)
		e = fail(http.StatusInternalServerError, "internal", "internal server error")
	}
	writeJSON(w, e.status, protocol.ErrorResponse{Error: e.code, Message: e.message})
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return fail(http.StatusBadRequest, "invalid_request", "invalid JSON body")
	}
	return nil
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *server) clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.cfg.TrustProxy {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
				parts := strings.Split(fwd, ",")
				return strings.TrimSpace(parts[len(parts)-1])
			}
		}
	}
	return host
}

func (s *server) limited(l *rateLimiter, h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow(s.clientAddr(r)) {
			writeError(w, r, fail(http.StatusTooManyRequests, "rate_limited", "too many requests, try again later"))
			return
		}
		if err := h(w, r); err != nil {
			writeError(w, r, err)
		}
	}
}

type viewerHandler func(http.ResponseWriter, *http.Request, *auth.Claims) error

func (s *server) viewer(h viewerHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, err := s.cfg.Verifier.Verify(bearer(r), auth.TypeAccess, auth.AudienceAccount)
		if err != nil {
			writeError(w, r, errUnauthorized)
			return
		}
		if err := h(w, r, claims); err != nil {
			writeError(w, r, err)
		}
	}
}

func (s *server) machine(h viewerHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, err := s.cfg.Verifier.Verify(bearer(r), auth.TypeMachine, auth.AudienceAccount)
		if err != nil {
			writeError(w, r, errUnauthorized)
			return
		}
		if err := h(w, r, claims); err != nil {
			writeError(w, r, err)
		}
	}
}

func (s *server) withHashSlot(ctx context.Context, f func()) error {
	select {
	case s.hashSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.hashSlots }()
	f()
	return nil
}

func (s *server) iceServers(subject string) []protocol.ICEServer {
	servers := []protocol.ICEServer{}
	if len(s.cfg.STUNURLs) > 0 {
		servers = append(servers, protocol.ICEServer{URLs: s.cfg.STUNURLs})
	}
	if len(s.cfg.TURNURLs) > 0 && s.cfg.TURNSecret != "" {
		user, cred := turnCredentials(s.cfg.TURNSecret, subject, s.cfg.Now(), turnCredentialTTL)
		servers = append(servers, protocol.ICEServer{URLs: s.cfg.TURNURLs, Username: user, Credential: cred})
	}
	return servers
}

// --- accounts and sessions ---

func (s *server) register(w http.ResponseWriter, r *http.Request) error {
	var req protocol.RegisterRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !validEmail(email) {
		return fail(http.StatusBadRequest, "invalid_email", "enter a valid email address")
	}
	if n := len([]rune(req.Password)); n < minPasswordLength || n > maxPasswordLength {
		return fail(http.StatusBadRequest, "invalid_password", fmt.Sprintf("the password must have %d to %d characters", minPasswordLength, maxPasswordLength))
	}
	var hash string
	var hashErr error
	if err := s.withHashSlot(r.Context(), func() { hash, hashErr = hashPassword(req.Password) }); err != nil {
		return err
	}
	if hashErr != nil {
		return hashErr
	}
	id, err := s.cfg.Store.CreateAccount(r.Context(), email, hash)
	if errors.Is(err, errEmailTaken) {
		return fail(http.StatusConflict, "email_taken", "an account with this email already exists")
	}
	if err != nil {
		return err
	}
	logf("account %s registered", id)
	writeJSON(w, http.StatusCreated, protocol.RegisterResponse{AccountID: id})
	return nil
}

func (s *server) signIn(w http.ResponseWriter, r *http.Request) error {
	var req protocol.SignInRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	acc, err := s.cfg.Store.AccountByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	hash := acc.PasswordHash
	if hash == "" {
		hash = dummyPasswordHash
	}
	var ok bool
	if err := s.withHashSlot(r.Context(), func() { ok = verifyPassword(req.Password, hash) }); err != nil {
		return err
	}
	if !ok || acc.ID == "" || acc.PasswordHash == "" {
		return fail(http.StatusUnauthorized, "invalid_credentials", "wrong email or password")
	}
	refresh, err := newSecret(refreshTokenPrefix)
	if err != nil {
		return err
	}
	sessionID, err := s.cfg.Store.CreateSession(r.Context(), acc.ID, hashSecret(refresh), s.cfg.Now().Add(refreshTokenLifetime))
	if err != nil {
		return err
	}
	return s.writeSession(w, session{ID: sessionID, AccountID: acc.ID, Email: acc.Email}, refresh)
}

func (s *server) refresh(w http.ResponseWriter, r *http.Request) error {
	var req protocol.RefreshRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if !strings.HasPrefix(req.RefreshToken, refreshTokenPrefix) {
		return errUnauthorized
	}
	next, err := newSecret(refreshTokenPrefix)
	if err != nil {
		return err
	}
	ses, err := s.cfg.Store.RotateSession(r.Context(), hashSecret(req.RefreshToken), hashSecret(next), s.cfg.Now().Add(refreshTokenLifetime))
	switch {
	case errors.Is(err, errTokenReused):
		logf("refresh token reuse detected, session revoked")
		return errUnauthorized
	case errors.Is(err, errNotFound):
		return errUnauthorized
	case err != nil:
		return err
	}
	return s.writeSession(w, ses, next)
}

func (s *server) writeSession(w http.ResponseWriter, ses session, refresh string) error {
	token, exp, err := s.cfg.Signer.Sign(auth.Claims{
		Type:             auth.TypeAccess,
		SessionID:        ses.ID,
		RegisteredClaims: jwt.RegisteredClaims{Subject: ses.AccountID},
	}, []string{auth.AudienceAccount, auth.AudienceSignaling}, auth.AccessTokenLifetime)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, protocol.SessionResponse{
		AccountID: ses.AccountID, Email: ses.Email,
		AccessToken: token, AccessTokenExpiresAt: exp,
		RefreshToken: refresh, SignalingURL: s.cfg.SignalingURL,
	})
	return nil
}

func (s *server) signOut(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	if err := s.cfg.Store.DeleteSession(r.Context(), c.SessionID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- machines and cameras (viewer side) ---

func (s *server) listMachines(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	machines, err := s.cfg.Store.ListMachines(r.Context(), c.Subject)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, protocol.MachinesResponse{Machines: machines})
	return nil
}

func (s *server) renameMachine(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	id := r.PathValue("id")
	name, err := s.decodeName(w, r)
	if err != nil {
		return err
	}
	if !isUUID(id) {
		return errMachineGone
	}
	if err := s.cfg.Store.RenameMachine(r.Context(), c.Subject, id, name); errors.Is(err, errNotFound) {
		return errMachineGone
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) deleteMachine(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	id := r.PathValue("id")
	if !isUUID(id) {
		return errMachineGone
	}
	if err := s.cfg.Store.DeleteMachine(r.Context(), c.Subject, id); errors.Is(err, errNotFound) {
		return errMachineGone
	} else if err != nil {
		return err
	}
	logf("machine %s removed by account %s", id, c.Subject)
	s.revokeOnSignaling(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// revokeOnSignaling disconnects a removed machine immediately (spec section 6.4). If the call
// fails, the machine drops out at the latest when its machine token expires.
func (s *server) revokeOnSignaling(ctx context.Context, machineID string) {
	if s.cfg.SignalingInternalURL == "" {
		return
	}
	token, _, err := s.cfg.Signer.Sign(auth.Claims{Type: auth.TypeService, RegisteredClaims: jwt.RegisteredClaims{Subject: auth.Issuer}},
		[]string{auth.AudienceSignaling}, auth.ServiceTokenLifetime)
	if err != nil {
		logf("revoke machine %s on signaling: %v", machineID, err)
		return
	}
	url := strings.TrimRight(s.cfg.SignalingInternalURL, "/") + protocol.RevokeMachinePathPrefix + machineID + "/revoke"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		logf("revoke machine %s on signaling: %v", machineID, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		logf("revoke machine %s on signaling: %v", machineID, err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		logf("revoke machine %s on signaling: HTTP %d", machineID, resp.StatusCode)
	}
}

func (s *server) renameCamera(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	id := r.PathValue("id")
	name, err := s.decodeName(w, r)
	if err != nil {
		return err
	}
	notFound := fail(http.StatusNotFound, "not_found", "camera not found")
	if !isUUID(id) {
		return notFound
	}
	if err := s.cfg.Store.RenameCamera(r.Context(), c.Subject, id, name); errors.Is(err, errNotFound) {
		return notFound
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) decodeName(w http.ResponseWriter, r *http.Request) (string, error) {
	var req protocol.RenameRequest
	if err := decode(w, r, &req); err != nil {
		return "", err
	}
	name, err := validName(req.Name)
	if err != nil {
		return "", fail(http.StatusBadRequest, "invalid_name", err.Error())
	}
	return name, nil
}

func (s *server) createPairingCode(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	code, exp, err := s.pairing.Create(c.Subject)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, protocol.PairingCodeResponse{Code: code, ExpiresAt: exp})
	return nil
}

func (s *server) createStreamGrant(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	var req protocol.StreamGrantRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	notFound := fail(http.StatusNotFound, "not_found", "camera not found")
	if !isUUID(req.MachineID) || !isUUID(req.CameraID) {
		return notFound
	}
	status, err := s.cfg.Store.CameraStatus(r.Context(), c.Subject, req.MachineID, req.CameraID)
	if errors.Is(err, errNotFound) {
		return notFound
	}
	if err != nil {
		return err
	}
	if status != protocol.CameraAvailable {
		return fail(http.StatusConflict, "camera_unavailable", "the camera is not available")
	}
	grant, exp, err := s.cfg.Signer.Sign(auth.Claims{
		Type:      auth.TypeGrant,
		SessionID: c.SessionID,
		MachineID: req.MachineID,
		CameraID:  req.CameraID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject: c.Subject,
			ID:      newUUID(),
		},
	}, []string{auth.AudienceSignaling}, auth.GrantLifetime)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, protocol.StreamGrantResponse{Grant: grant, ExpiresAt: exp, ICEServers: s.iceServers(c.Subject)})
	return nil
}

// --- machine side ---

func (s *server) pair(w http.ResponseWriter, r *http.Request) error {
	var req protocol.PairRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	name, err := validName(req.Name)
	if err != nil {
		return fail(http.StatusBadRequest, "invalid_name", err.Error())
	}
	accountID, ok := s.pairing.Redeem(req.Code)
	if !ok {
		if !s.pairFailures.Allow("all") {
			return fail(http.StatusTooManyRequests, "rate_limited", "too many failed pairing attempts, try again later")
		}
		return fail(http.StatusUnauthorized, "invalid_code", "the pairing code is wrong or expired")
	}
	credential, err := newSecret(credentialPrefix)
	if err != nil {
		return err
	}
	id, err := s.cfg.Store.CreateMachine(r.Context(), accountID, name, hashSecret(credential))
	if err != nil {
		return err
	}
	logf("machine %s paired with account %s", id, accountID)
	writeJSON(w, http.StatusCreated, protocol.PairResponse{MachineID: id, Credential: credential})
	return nil
}

func (s *server) machineToken(w http.ResponseWriter, r *http.Request) error {
	credential := bearer(r)
	if !strings.HasPrefix(credential, credentialPrefix) {
		return errUnauthorized
	}
	m, err := s.cfg.Store.MachineByCredential(r.Context(), hashSecret(credential))
	if errors.Is(err, errNotFound) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	token, exp, err := s.cfg.Signer.Sign(auth.Claims{
		Type:             auth.TypeMachine,
		AccountID:        m.AccountID,
		RegisteredClaims: jwt.RegisteredClaims{Subject: m.MachineID},
	}, []string{auth.AudienceAccount, auth.AudienceSignaling}, auth.MachineTokenLifetime)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, protocol.MachineTokenResponse{
		MachineID: m.MachineID, Token: token, ExpiresAt: exp,
		SignalingURL: s.cfg.SignalingURL, ICEServers: s.iceServers(m.MachineID),
	})
	return nil
}

func (s *server) reportCameras(w http.ResponseWriter, r *http.Request, c *auth.Claims) error {
	var req protocol.CameraReport
	if err := decode(w, r, &req); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, cam := range req.Cameras {
		if cam.DeviceID == "" || len(cam.DeviceID) > 256 || seen[cam.DeviceID] {
			return fail(http.StatusBadRequest, "invalid_camera", "camera device IDs must be unique and non-empty")
		}
		seen[cam.DeviceID] = true
		name, err := validName(cam.Name)
		if err != nil {
			name = "Camera"
		}
		req.Cameras[i].Name = name
	}
	cameras, err := s.cfg.Store.ReportCameras(r.Context(), c.Subject, req.Cameras)
	if errors.Is(err, errNotFound) {
		return errUnauthorized // the machine was removed; its token is still valid for a few minutes
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, protocol.CameraReportResponse{Cameras: cameras})
	return nil
}
