package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
)

// AudioReader captures audio using the arecord command (no cgo needed)
type AudioReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openMic opens an ALSA capture via arecord subprocess
func openMic(device string) (*AudioReader, error) {
	args := []string{
		"-f", "S16_LE",
		"-r", "48000",
		"-c", "2",
		"-t", "raw",
		"-q",
	}
	if device != "" && device != "default" {
		args = append([]string{"-D", device}, args...)
	}

	cmd := exec.Command("arecord", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("arecord: %w (sudo apt install alsa-utils)", err)
	}

	log.Printf("Opened mic: %s via arecord", device)
	return &AudioReader{
		stdout: stdout,
		cmd:    cmd,
	}, nil
}

// Read reads audio data
func (a *AudioReader) Read(p []byte) (int, error) {
	return a.stdout.Read(p)
}

// Close closes the audio capture
func (a *AudioReader) Close() error {
	if a.cmd != nil && a.cmd.Process != nil {
		a.cmd.Process.Kill()
		a.cmd.Wait()
	}
	return nil
}
