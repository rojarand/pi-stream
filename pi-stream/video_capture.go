package main

import (
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"time"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)", // Software encoder - reliable browser compatibility
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "ultrafast",
				"-tune", "zerolatency",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
		{
			"h264_v4l2m2m", // Pi 4/5 with Bookworm (V4L2 mem2mem)
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-vf", "format=yuv420p",
				"-c:v", "h264_v4l2m2m",
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-f", "h264",
				"-an",
				"pipe:1",
			},
		},
	}

	for _, enc := range encoders {
		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available", enc.name)
			continue
		}

		// Brief check of stderr for fatal errors
		checkDone := make(chan struct{})
		var checkOutput string
		go func() {
			buf := make([]byte, 2048)
			n, _ := stderr.Read(buf)
			checkOutput = string(buf[:n])
			close(checkDone)
		}()
		select {
		case <-checkDone:
		case <-time.After(2 * time.Second):
		}

		// Check for fatal errors
		if strings.Contains(checkOutput, "Unknown encoder") ||
			strings.Contains(checkOutput, "Invalid argument") {
			cmd.Process.Kill()
			cmd.Wait()
			log.Printf("Encoder %s failed: %s", enc.name, checkOutput[:min(200, len(checkOutput))])
			continue
		}

		// Log ffmpeg startup
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := stderr.Read(buf)
				if err != nil {
					return
				}
				s := string(buf[:n])
				if !strings.Contains(s, "frame=") {
					log.Printf("ffmpeg: %s", s)
				}
			}
		}()

		log.Printf("Opened camera: %s %dx%d@%d via %s", device, width, height, fps, enc.name)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found")
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Read reads a raw YUV420P frame
func (v *VideoReader) Read(p []byte) (int, error) {
	return v.stdout.Read(p)
}

// Close closes the video capture
func (v *VideoReader) Close() error {
	if v.cmd != nil && v.cmd.Process != nil {
		v.cmd.Process.Kill()
		v.cmd.Wait()
	}
	return nil
}
