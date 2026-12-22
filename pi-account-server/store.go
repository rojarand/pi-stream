package main

import (
	"context"
	"errors"
	"time"

	"pi-common/protocol"
)

var (
	errNotFound   = errors.New("not found")
	errEmailTaken = errors.New("email already registered")
	// errTokenReused means a rotated refresh token was presented again; the session was revoked.
	errTokenReused = errors.New("refresh token reused")
)

type account struct {
	ID           string
	Email        string
	PasswordHash string
}

type session struct {
	ID        string
	AccountID string
	Email     string
}

type machineIdentity struct {
	MachineID string
	AccountID string
}

// Store is the persistence used by the HTTP handlers. postgresStore is the implementation; tests
// use an in-memory fake.
type Store interface {
	CreateAccount(ctx context.Context, email, passwordHash string) (string, error)
	AccountByEmail(ctx context.Context, email string) (account, error)

	CreateSession(ctx context.Context, accountID string, refreshHash []byte, expiresAt time.Time) (string, error)
	// RotateSession replaces the refresh token. A token that was already rotated revokes the
	// session and returns errTokenReused; an unknown or expired token returns errNotFound.
	RotateSession(ctx context.Context, oldHash, newHash []byte, expiresAt time.Time) (session, error)
	DeleteSession(ctx context.Context, sessionID string) error

	ListMachines(ctx context.Context, accountID string) ([]protocol.Machine, error)
	CreateMachine(ctx context.Context, accountID, name string, credentialHash []byte) (string, error)
	RenameMachine(ctx context.Context, accountID, machineID, name string) error
	DeleteMachine(ctx context.Context, accountID, machineID string) error
	// MachineByCredential returns the machine and updates last_seen_at.
	MachineByCredential(ctx context.Context, credentialHash []byte) (machineIdentity, error)

	RenameCamera(ctx context.Context, accountID, cameraID, name string) error
	// ReportCameras upserts the available cameras and marks the others unavailable.
	ReportCameras(ctx context.Context, machineID string, cameras []protocol.ReportedCamera) ([]protocol.Camera, error)
	// CameraStatus returns the status of a camera owned by the account through the machine.
	CameraStatus(ctx context.Context, accountID, machineID, cameraID string) (string, error)
}
