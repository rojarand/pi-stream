// Package protocol holds the wire formats shared by the Go services: the v1 signaling protocol
// (docs/TECHNICAL_SPECIFICATION.md section 9.2) and the pi-account-server REST API (section 9.3).
package protocol

import "encoding/json"

// Signaling message types.
const (
	TypeHello            = "hello"
	TypeWelcome          = "welcome"
	TypeAuth             = "auth"
	TypePresence         = "presence"
	TypePresenceChanged  = "presence.changed"
	TypeInventoryChanged = "inventory.changed"
	TypeStreamStart      = "stream.start"
	TypeOffer            = "offer"
	TypeAnswer           = "answer"
	TypeCandidate        = "candidate"
	TypeStreamEnd        = "stream.end"
	TypeError            = "error"
)

// Roles reported in welcome.
const (
	RoleViewer  = "viewer"
	RoleMachine = "machine"
)

// stream.end reasons.
const (
	ReasonStopped           = "stopped"
	ReasonUnauthorized      = "unauthorized"
	ReasonCameraUnavailable = "camera_unavailable"
	ReasonMachineOffline    = "machine_offline"
	ReasonBusy              = "busy"
	ReasonFailed            = "failed"
)

// error codes.
const (
	ErrUnknownType    = "unknown_type"
	ErrInvalidMessage = "invalid_message"
	ErrNotAllowed     = "not_allowed"
	ErrDuplicate      = "duplicate_stream"
	ErrRateLimited    = "rate_limited"
	ErrUnauthorized   = "unauthorized"
)

// WebSocket close codes.
const (
	CloseInvalidMessage = 4400
	CloseUnauthorized   = 4401
	CloseRevoked        = 4403
	CloseTokenExpired   = 4408
)

// Signaling limits.
const (
	SignalingPath   = "/v1/ws"
	MaxMessageBytes = 64 * 1024
)

// Envelope is every v1 signaling message.
type Envelope struct {
	Type    string          `json:"type"`
	Stream  string          `json:"stream,omitempty"`
	ID      string          `json:"id,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

// NewEnvelope builds an envelope with a marshalled payload.
func NewEnvelope(msgType, stream string, payload any) (Envelope, error) {
	if payload == nil {
		payload = struct{}{}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{Type: msgType, Stream: stream, Payload: raw}, nil
}

// ClientInfo identifies the client software in hello.
type ClientInfo struct {
	App     string `json:"app"`
	Version string `json:"version"`
}

type Hello struct {
	Token  string     `json:"token"`
	Client ClientInfo `json:"client"`
}

type Welcome struct {
	Role string `json:"role"`
	ID   string `json:"id"`
}

type Auth struct {
	Token string `json:"token"`
}

type MachinePresence struct {
	MachineID string `json:"machineId"`
	Online    bool   `json:"online"`
}

type Presence struct {
	Machines []MachinePresence `json:"machines"`
}

type InventoryChanged struct {
	MachineID string `json:"machineId,omitempty"`
}

// StreamStartViewer is stream.start from a viewer.
type StreamStartViewer struct {
	Grant string `json:"grant"`
}

// StreamStartMachine is stream.start forwarded to the machine.
type StreamStartMachine struct {
	CameraID string `json:"cameraId"`
}

type SDP struct {
	SDP string `json:"sdp"`
}

type Candidate struct {
	Candidate     string  `json:"candidate"`
	SDPMid        *string `json:"sdpMid,omitempty"`
	SDPMLineIndex *uint16 `json:"sdpMLineIndex,omitempty"`
}

type StreamEnd struct {
	Reason string `json:"reason"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Ref     string `json:"ref,omitempty"`
}
