package main

import (
	"fmt"
	"log"

	"github.com/blackjack/webcam"
)

// VideoCapture represents a video capture device using the webcam library (direct V4L2 access)
type VideoCapture struct {
	cam    *webcam.Webcam
	width  int
	height int
	fps    int
	format uint32
}

// Constants for pixel formats (from V4L2)
const (
	CAMERA_FMT_H264  = 0x34363248 // "H264" in little endian
	CAMERA_FMT_YUYV  = 0x56595559 // "YUYV" in little endian
	CAMERA_FMT_MJPEG = 0x47504a4d // "MJPG" in little endian
)

// NewVideoCapture creates a new VideoCapture instance using the webcam library
func NewVideoCapture(devicePath string, width, height, fps int) (*VideoCapture, error) {
	cam, err := webcam.Open(devicePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open camera: %w", err)
	}

	// Enumerate supported formats and frame sizes
	supportedFormats := cam.GetSupportedFormats()
	foundFormat := false
	var chosenFormat webcam.PixelFormat

	for format := range supportedFormats {
		// Prioritize H264 format if available
		if uint32(format) == CAMERA_FMT_H264 {
			chosenFormat = format
			foundFormat = true
			log.Printf("Selected H264 format")
			break
		}
		// Fallback to YUYV or MJPEG if H264 isn't available
		if !foundFormat && (uint32(format) == CAMERA_FMT_YUYV || uint32(format) == CAMERA_FMT_MJPEG) {
			chosenFormat = format
			foundFormat = true
			log.Printf("Selected format 0x%08x as fallback", uint32(format))
		}
	}

	if !foundFormat {
		cam.Close()
		return nil, fmt.Errorf("no suitable pixel format found")
	}

	// Set the format - Get the resulting format, width, and height
	resultFormat, resultWidth, resultHeight, err := cam.SetImageFormat(chosenFormat, uint32(width), uint32(height))
	if err != nil {
		cam.Close()
		return nil, fmt.Errorf("failed to set image format: %w", err)
	}

	// Set the framerate
	err = cam.SetFramerate(float32(fps))
	if err != nil {
		cam.Close()
		return nil, fmt.Errorf("failed to set framerate: %w", err)
	}

	// Start streaming
	err = cam.StartStreaming()
	if err != nil {
		cam.Close()
		return nil, fmt.Errorf("failed to start streaming: %w", err)
	}

	log.Printf("Successfully opened camera: %s %dx%d@%d format:0x%08x (result: %dx%d)", 
		devicePath, width, height, fps, uint32(resultFormat), resultWidth, resultHeight)

	videoCapture := &VideoCapture{
		cam:    cam,
		width:  int(resultWidth),
		height: int(resultHeight),
		fps:    fps,
		format: uint32(resultFormat),
	}

	return videoCapture, nil
}

// CaptureFrame captures a single frame from the video device
func (vc *VideoCapture) CaptureFrame() ([]byte, error) {
	// Timeout for frame capture (5 seconds in milliseconds)
	timeoutSec := uint32(5000)

	err := vc.cam.WaitForFrame(timeoutSec)
	if err != nil {
		return nil, fmt.Errorf("waiting for frame failed: %w", err)
	}

	// Capture a frame from the camera
	frame, err := vc.cam.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("reading frame failed: %w", err)
	}

	// If the frame is empty, return nil
	if len(frame) == 0 {
		return nil, nil
	}

	// Log frame size and first 5 bytes in hex for debugging
	log.Printf("Captured frame: %d bytes, First 5 bytes (hex): %x, Format: 0x%08x", 
		len(frame), frame[:min(len(frame), 5)], vc.format)

	// Return a copy of the frame data
	result := make([]byte, len(frame))
	copy(result, frame)
	return result, nil
}

// Close closes the video capture device
func (vc *VideoCapture) Close() error {
	if vc.cam != nil {
		vc.cam.StopStreaming()
		vc.cam.Close()
	}
	return nil
}