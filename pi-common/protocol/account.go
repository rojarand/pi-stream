package protocol

import "time"

// pi-account-server REST API v1. Errors are returned as ErrorResponse with a 4xx/5xx status.

// ICEServer is an RTCIceServer: STUN, or TURN with time-limited credentials.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// POST /v1/accounts
type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type RegisterResponse struct {
	AccountID string `json:"accountId"`
}

// POST /v1/sessions
type SignInRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// POST /v1/sessions/refresh
type RefreshRequest struct {
	RefreshToken string `json:"refreshToken"`
}

// SessionResponse is returned by sign-in and refresh.
type SessionResponse struct {
	AccountID            string    `json:"accountId"`
	Email                string    `json:"email"`
	AccessToken          string    `json:"accessToken"`
	AccessTokenExpiresAt time.Time `json:"accessTokenExpiresAt"`
	RefreshToken         string    `json:"refreshToken"`
	SignalingURL         string    `json:"signalingUrl"`
}

// GET /v1/machines
type Camera struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	DeviceID   string     `json:"deviceId"`
	Status     string     `json:"status"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
}

type Machine struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastSeenAt *time.Time `json:"lastSeenAt,omitempty"`
	Cameras    []Camera   `json:"cameras"`
}

type MachinesResponse struct {
	Machines []Machine `json:"machines"`
}

// PATCH /v1/machines/{id}, PATCH /v1/cameras/{id}
type RenameRequest struct {
	Name string `json:"name"`
}

// POST /v1/pairing-codes
type PairingCodeResponse struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// POST /v1/stream-grants
type StreamGrantRequest struct {
	MachineID string `json:"machineId"`
	CameraID  string `json:"cameraId"`
}

type StreamGrantResponse struct {
	Grant      string      `json:"grant"`
	ExpiresAt  time.Time   `json:"expiresAt"`
	ICEServers []ICEServer `json:"iceServers"`
}

// POST /v1/machines/pair (no authentication; the pairing code is the credential)
type PairRequest struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type PairResponse struct {
	MachineID  string `json:"machineId"`
	Credential string `json:"credential"`
}

// POST /v1/machine/token (Authorization: Bearer <machine credential>)
type MachineTokenResponse struct {
	MachineID    string      `json:"machineId"`
	Token        string      `json:"token"`
	ExpiresAt    time.Time   `json:"expiresAt"`
	SignalingURL string      `json:"signalingUrl"`
	ICEServers   []ICEServer `json:"iceServers"`
}

// PUT /v1/machine/cameras (Authorization: Bearer <machine token>)
type ReportedCamera struct {
	DeviceID string `json:"deviceId"`
	// Name proposed for a new camera record; existing records keep the owner's name.
	Name string `json:"name"`
}

type CameraReport struct {
	// Cameras currently available. Known cameras missing here become unavailable.
	Cameras []ReportedCamera `json:"cameras"`
}

type CameraReportResponse struct {
	Cameras []Camera `json:"cameras"`
}

// Camera status values.
const (
	CameraAvailable   = "available"
	CameraUnavailable = "unavailable"
)

// Internal signaling endpoint called by pi-account-server with a service token.
const RevokeMachinePathPrefix = "/internal/v1/machines/" // + {id} + "/revoke"
