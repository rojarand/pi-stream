package main

import (
	"bytes"
	"context"
	"sort"
	"sync"
	"time"

	"pi-common/protocol"
)

// memoryStore is an in-memory Store with the same semantics as postgresStore, for handler tests.
type memoryStore struct {
	mu       sync.Mutex
	accounts map[string]*account
	sessions map[string]*memSession
	machines map[string]*memMachine
	cameras  map[string]*memCamera
	now      func() time.Time
}

type memSession struct {
	session
	hash, previous []byte
	expires        time.Time
}

type memMachine struct {
	protocol.Machine
	accountID      string
	credentialHash []byte
}

type memCamera struct {
	protocol.Camera
	machineID string
}

func newMemoryStore(now func() time.Time) *memoryStore {
	return &memoryStore{
		accounts: map[string]*account{}, sessions: map[string]*memSession{},
		machines: map[string]*memMachine{}, cameras: map[string]*memCamera{}, now: now,
	}
}

func (m *memoryStore) CreateAccount(_ context.Context, email, hash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.Email == email {
			return "", errEmailTaken
		}
	}
	id := newUUID()
	m.accounts[id] = &account{ID: id, Email: email, PasswordHash: hash}
	return id, nil
}

func (m *memoryStore) AccountByEmail(_ context.Context, email string) (account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.Email == email {
			return *a, nil
		}
	}
	return account{}, errNotFound
}

func (m *memoryStore) CreateSession(_ context.Context, accountID string, hash []byte, exp time.Time) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := newUUID()
	m.sessions[id] = &memSession{session: session{ID: id, AccountID: accountID, Email: m.accounts[accountID].Email}, hash: hash, expires: exp}
	return id, nil
}

func (m *memoryStore) RotateSession(_ context.Context, oldHash, newHash []byte, exp time.Time) (session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.sessions {
		if bytes.Equal(s.hash, oldHash) && m.now().Before(s.expires) {
			s.previous, s.hash, s.expires = s.hash, newHash, exp
			return s.session, nil
		}
		if s.previous != nil && bytes.Equal(s.previous, oldHash) {
			delete(m.sessions, id)
			return session{}, errTokenReused
		}
	}
	return session{}, errNotFound
}

func (m *memoryStore) DeleteSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
	return nil
}

func (m *memoryStore) ListMachines(_ context.Context, accountID string) ([]protocol.Machine, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []protocol.Machine{}
	for _, mac := range m.machines {
		if mac.accountID != accountID || mac.credentialHash == nil {
			continue
		}
		item := mac.Machine
		item.Cameras = []protocol.Camera{}
		for _, c := range m.cameras {
			if c.machineID == mac.ID {
				item.Cameras = append(item.Cameras, c.Camera)
			}
		}
		sort.Slice(item.Cameras, func(i, j int) bool { return item.Cameras[i].Name < item.Cameras[j].Name })
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *memoryStore) CreateMachine(_ context.Context, accountID, name string, hash []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := newUUID()
	now := m.now()
	m.machines[id] = &memMachine{Machine: protocol.Machine{ID: id, Name: name, CreatedAt: now, LastSeenAt: &now}, accountID: accountID, credentialHash: hash}
	return id, nil
}

func (m *memoryStore) RenameMachine(_ context.Context, accountID, machineID, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mac, ok := m.machines[machineID]
	if !ok || mac.accountID != accountID || mac.credentialHash == nil {
		return errNotFound
	}
	mac.Name = name
	return nil
}

func (m *memoryStore) DeleteMachine(_ context.Context, accountID, machineID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mac, ok := m.machines[machineID]
	if !ok || mac.accountID != accountID {
		return errNotFound
	}
	delete(m.machines, machineID)
	for id, c := range m.cameras {
		if c.machineID == machineID {
			delete(m.cameras, id)
		}
	}
	return nil
}

func (m *memoryStore) MachineByCredential(_ context.Context, hash []byte) (machineIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mac := range m.machines {
		if mac.credentialHash != nil && bytes.Equal(mac.credentialHash, hash) {
			now := m.now()
			mac.LastSeenAt = &now
			return machineIdentity{MachineID: mac.ID, AccountID: mac.accountID}, nil
		}
	}
	return machineIdentity{}, errNotFound
}

func (m *memoryStore) RenameCamera(_ context.Context, accountID, cameraID, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cameras[cameraID]
	if !ok || m.machines[c.machineID] == nil || m.machines[c.machineID].accountID != accountID {
		return errNotFound
	}
	c.Name = name
	return nil
}

func (m *memoryStore) ReportCameras(_ context.Context, machineID string, reported []protocol.ReportedCamera) ([]protocol.Camera, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mac, ok := m.machines[machineID]; !ok || mac.credentialHash == nil {
		return nil, errNotFound
	}
	now := m.now()
	available := map[string]bool{}
	for _, r := range reported {
		available[r.DeviceID] = true
		found := false
		for _, c := range m.cameras {
			if c.machineID == machineID && c.DeviceID == r.DeviceID {
				c.Status, c.LastSeenAt, found = protocol.CameraAvailable, &now, true
			}
		}
		if !found {
			id := newUUID()
			m.cameras[id] = &memCamera{Camera: protocol.Camera{ID: id, Name: r.Name, DeviceID: r.DeviceID, Status: protocol.CameraAvailable, LastSeenAt: &now}, machineID: machineID}
		}
	}
	out := []protocol.Camera{}
	for _, c := range m.cameras {
		if c.machineID != machineID {
			continue
		}
		if !available[c.DeviceID] {
			c.Status = protocol.CameraUnavailable
		}
		out = append(out, c.Camera)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memoryStore) CameraStatus(_ context.Context, accountID, machineID, cameraID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cameras[cameraID]
	mac := m.machines[machineID]
	if !ok || c.machineID != machineID || mac == nil || mac.accountID != accountID || mac.credentialHash == nil {
		return "", errNotFound
	}
	return c.Status, nil
}
