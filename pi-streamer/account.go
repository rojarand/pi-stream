package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pi-common/protocol"
)

// errCredentialRejected means the account server no longer knows this machine (it was removed
// from the account): it must be paired again.
var errCredentialRejected = errors.New("machine credential rejected (removed from the account?)")

// accountClient talks to pi-account-server.
type accountClient struct {
	baseURL string
	http    *http.Client
}

func newAccountClient(baseURL string) *accountClient {
	return &accountClient{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 15 * time.Second}}
}

func (a *accountClient) do(ctx context.Context, method, path, bearer string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e protocol.ErrorResponse
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		if e.Message == "" {
			e.Message = resp.Status
		}
		return resp.StatusCode, fmt.Errorf("%s %s: %s", method, path, e.Message)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("%s %s: decode response: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

func (a *accountClient) Pair(ctx context.Context, code, name string) (protocol.PairResponse, error) {
	var out protocol.PairResponse
	_, err := a.do(ctx, http.MethodPost, "/v1/machines/pair", "", protocol.PairRequest{Code: code, Name: name}, &out)
	return out, err
}

func (a *accountClient) MachineToken(ctx context.Context, credential string) (protocol.MachineTokenResponse, error) {
	var out protocol.MachineTokenResponse
	status, err := a.do(ctx, http.MethodPost, "/v1/machine/token", credential, nil, &out)
	if status == http.StatusUnauthorized {
		return out, errCredentialRejected
	}
	return out, err
}

func (a *accountClient) ReportCameras(ctx context.Context, token string, cameras []protocol.ReportedCamera) ([]protocol.Camera, error) {
	var out protocol.CameraReportResponse
	if cameras == nil {
		cameras = []protocol.ReportedCamera{}
	}
	status, err := a.do(ctx, http.MethodPut, "/v1/machine/cameras", token, protocol.CameraReport{Cameras: cameras}, &out)
	if status == http.StatusUnauthorized {
		return nil, errCredentialRejected
	}
	return out.Cameras, err
}

// credential is the machine identity stored in the state directory (never the user's login).
type credential struct {
	MachineID  string `json:"machineId"`
	Credential string `json:"credential"`
}

func credentialPath(stateDir string) string { return filepath.Join(stateDir, "machine.json") }

func loadCredential(stateDir string) (credential, error) {
	var c credential
	data, err := os.ReadFile(credentialPath(stateDir))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil || c.Credential == "" {
		return c, fmt.Errorf("%s: invalid credential file", credentialPath(stateDir))
	}
	return c, nil
}

func saveCredential(stateDir string, c credential) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := credentialPath(stateDir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, credentialPath(stateDir))
}
