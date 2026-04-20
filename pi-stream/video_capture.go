package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// VideoReader captures video using ffmpeg subprocess (VP8 encoded)
type VideoReader struct {
	stdout io.ReadCloser
	cmd    *exec.Cmd
}

// VideoFileReader reads video frames from either a raw H.264 file or an FFmpeg-converted stream
type VideoFileReader struct {
	file     *os.File      // For raw H.264 files
	filePath string        // For raw H.264 files
	stdout   io.ReadCloser // For FFmpeg converted streams
	cmd      *exec.Cmd     // For FFmpeg converted streams
}

// openCamera opens a video capture via ffmpeg, encoding to H.264 using Pi's hardware encoder
func openCamera(device string, width, height, fps int) (*VideoReader, error) {
	// Try hardware encoders in order of preference
	encoders := []struct {
		name string
		args []string
	}{
		{
			"libx264 (software)",
			[]string{
				"-f", "v4l2",
				"-framerate", fmt.Sprintf("%d", fps),
				"-video_size", fmt.Sprintf("%dx%d", width, height),
				"-i", device,
				"-c:v", "libx264",
				"-preset", "veryfast", // Changed from ultrafast
				"-tune", "zerolatency",
				"-profile:v", "baseline", // Better browser compatibility
				"-level", "4.0", // Ensure compatibility
				"-b:v", "1M",
				"-g", fmt.Sprintf("%d", fps*2),
				"-pix_fmt", "yuv420p",
				"-f", "h264", // Raw H.264 format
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
				"-vf", "format=yuv420p", // Ensure correct pixel format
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
		log.Printf("Trying encoder: %s", enc.name)

		cmd := exec.Command("ffmpeg", enc.args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			log.Printf("Error creating stderr pipe for %s: %v", enc.name, err)
			continue
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			log.Printf("Error creating stdout pipe for %s: %v", enc.name, err)
			continue
		}

		if err := cmd.Start(); err != nil {
			log.Printf("Encoder %s not available: %v", enc.name, err)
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
			log.Printf("Encoder %s failed with error: %s", enc.name, checkOutput)
			cmd.Process.Kill()
			cmd.Wait()
			continue
		}

		// Start reading stderr continuously to capture any ongoing errors
		go func(encoderName string) {
			scanner := bufio.NewScanner(stderr)
			for scanner.Scan() {
				line := scanner.Text()
				if !strings.Contains(line, "frame=") && !strings.Contains(line, "fps=") && !strings.Contains(line, "bitrate=") {
					log.Printf("FFmpeg [%s]: %s", encoderName, line)
				}
			}
		}(enc.name)

		log.Printf("Successfully opened camera with %s: %s %dx%d@%d", enc.name, device, width, height, fps)
		return &VideoReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	}

	return nil, fmt.Errorf("no working video encoder found - make sure ffmpeg is installed and camera is accessible")
}

// openVideoFile opens a video file for streaming, converting MP4 to raw H.264 if needed
func openVideoFile(filePath string) (*VideoFileReader, error) {
	// Check if file exists and is readable
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("could not open video file: %w", err)
	}
	file.Close() // Just checking if the file exists

	// Check the file extension to determine how to handle it
	ext := strings.ToLower(filepath.Ext(filePath))
	
	// If it's an MP4 file, use FFmpeg to convert to raw H.264 stream
	if ext == ".mp4" || ext == ".mov" || ext == ".avi" || ext == ".mkv" || ext == ".wmv" {
		log.Printf("Detected video container format (%s), converting to raw H.264 stream", ext)
		
		args := []string{
			"-re",                   // Read input at native frame rate
			"-stream_loop", "-1",    // Loop the input infinitely
			"-i", filePath,          // Input file
			"-c:v", "libx264",      // Encode to H.264
			"-preset", "veryfast",   // Fast encoding
			"-tune", "zerolatency",  // Optimize for low latency
			"-profile:v", "baseline", // Baseline profile for better compatibility
			"-level", "4.0",         // Level 4.0 for compatibility
			"-b:v", "1M",            // Bitrate
			"-maxrate", "1M",        // Max bitrate
			"-bufsize", "2M",        // Buffer size
			"-pix_fmt", "yuv420p",   // Pixel format for compatibility
			"-g", "30",              // GOP size (keyframe interval)
			"-keyint_min", "30",     // Minimum keyframe interval
			"-sc_threshold", "0",    // Disable scene change detection for keyframes
			"-f", "h264",           // Output format for H.264 raw stream
			"-an",                   // No audio (will be captured separately)
			"pipe:1",
		}

		cmd := exec.Command("ffmpeg", args...)

		stderr, err := cmd.StderrPipe()
		if err != nil {
			return nil, fmt.Errorf("error creating stderr pipe: %w", err)
		}

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, fmt.Errorf("error creating stdout pipe: %w", err)
		}

		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("could not start ffmpeg: %w (make sure ffmpeg is installed)", err)
		}

		// Check if the file could be processed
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

		// Check for file not found or other fatal errors
		if strings.Contains(checkOutput, "Invalid argument") || strings.Contains(checkOutput, "could not find") {
			cmd.Process.Kill()
			cmd.Wait()
			return nil, fmt.Errorf("error processing video file: %s", checkOutput)
		}

		// Start reading stderr continuously to capture any ongoing errors
		go func() {
			scanner := bufio.NewScanner(stderr)
			for scanner.Scan() {
				line := scanner.Text()
				if !strings.Contains(line, "frame=") && !strings.Contains(line, "fps=") && !strings.Contains(line, "bitrate=") && !strings.Contains(line, "Duration:") {
					log.Printf("FFmpeg [file conversion]: %s", line)
				}
			}
		}()

		log.Printf("Successfully opened video file with FFmpeg conversion: %s", filePath)
		return &VideoFileReader{
			stdout: stdout,
			cmd:    cmd,
		}, nil
	} else {
		// For raw H.264 files, read directly
		file, err := os.Open(filePath)
		if err != nil {
			return nil, fmt.Errorf("could not open video file: %w", err)
		}

		// Verify this is an H.264 raw stream file by checking for H.264 start codes
		buffer := make([]byte, 1024)
		n, err := file.Read(buffer)
		if err != nil && err != io.EOF {
			file.Close()
			return nil, fmt.Errorf("error reading video file: %w", err)
		}

		// Look for H.264 start codes (0x00000001 or 0x000001)
		hasStartCode := false
		for i := 0; i < n-3; i++ {
			if (buffer[i] == 0x00 && buffer[i+1] == 0x00 && buffer[i+2] == 0x00 && buffer[i+3] == 0x01) ||
				(buffer[i] == 0x00 && buffer[i+1] == 0x00 && buffer[i+2] == 0x01) {
				hasStartCode = true
				break
			}
		}

		if !hasStartCode {
			log.Printf("Warning: File %s doesn't appear to contain raw H.264 stream with start codes", filePath)
		}

		// Seek back to beginning
		_, err = file.Seek(0, 0)
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("could not seek to beginning of file: %w", err)
		}

		log.Printf("Successfully opened raw H.264 video file for direct reading: %s", filePath)
		return &VideoFileReader{
			file:     file,
			filePath: filePath,
		}, nil
	}
}

// Read implements the MediaReader interface
func (v *VideoFileReader) Read(p []byte) (int, error) {
	// If we have an FFmpeg command running, read from its stdout
	if v.stdout != nil {
		return v.stdout.Read(p)
	}
	// Otherwise, read from the raw file
	return v.file.Read(p)
}

// Close implements the MediaReader interface
func (v *VideoFileReader) Close() error {
	if v.stdout != nil {
		// If we have an FFmpeg command, kill it
		if v.cmd != nil && v.cmd.Process != nil {
			v.cmd.Process.Kill()
			v.cmd.Wait()
		}
		return v.stdout.Close()
	}
	// Otherwise, close the raw file
	return v.file.Close()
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