package main

import (
	"fmt"
	"log"
	"syscall"
	"unsafe"

	"github.com/blackjack/webcam"
	"golang.org/x/sys/unix"
)

// VideoCapture represents a video capture device using the webcam library (direct V4L2 access)
type VideoCapture struct {
	cam    *webcam.Webcam
	width  int
	height int
	fps    int
	format uint32
	devicePath string // Store device path for direct control
}

// Constants for pixel formats (from V4L2)
const (
	CAMERA_FMT_H264  = 0x34363248 // "H264" in little endian
	CAMERA_FMT_YUYV  = 0x56595559 // "YUYV" in little endian
	CAMERA_FMT_MJPEG = 0x47504a4d // "MJPG" in little endian
)

// V4L2 Control IDs
const (
	V4L2_CID_MPEG_VIDEO_GOP_SIZE         = 0x990904 // GOP size (keyframe interval)
	V4L2_CID_MPEG_VIDEO_REPEAT_SEQ_HEADER = 0x99090f // Repeat sequence headers
	V4L2_CID_MPEG_VIDEO_FORCE_KEY_FRAME   = 0x99091c // Force keyframe
)

// Structure for V4L2 control
type v4l2_control struct {
	id    uint32
	value int32
}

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

	// Attempt to configure camera to generate key frames more frequently
	// This is critical for H.264 playback in browsers
	if uint32(chosenFormat) == CAMERA_FMT_H264 {
		log.Println("Configuring H.264 camera for better keyframe support")
		
		// Try to set GOP size to 15 (meaning every 15th frame is a keyframe)
		// This is approximately 2 keyframes per second at 30fps
		if err := setH264KeyframeInterval(devicePath, 15); err != nil {
			log.Printf("Warning: Could not set keyframe interval: %v", err)
			log.Println("Camera may not support forced keyframes - this could cause browser playback issues")
		} else {
			log.Println("Successfully set H.264 keyframe interval (GOP size) to 15 (keyframe every ~0.5 seconds)")
		}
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
		devicePath: devicePath,
	}

	return videoCapture, nil
}

// setH264KeyframeInterval attempts to set the H.264 keyframe interval via V4L2 controls
func setH264KeyframeInterval(devicePath string, gopSize int) error {
	// Open the device to set controls
	fd, err := unix.Open(devicePath, syscall.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("failed to open device for control: %w", err)
	}
	defer unix.Close(fd)

	// Prepare the control structure
	ctrl := v4l2_control{
		id:    V4L2_CID_MPEG_VIDEO_GOP_SIZE,
		value: int32(gopSize),
	}

	// Call the ioctl
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(0x40045618), // VIDIOC_S_CTRL
		uintptr(unsafe.Pointer(&ctrl)),
	)

	if errno != 0 {
		return fmt.Errorf("ioctl failed with errno %d", int(errno))
	}

	return nil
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

	// Detect frame type for debugging purposes
	if len(frame) >= 5 {
		// Check for H.264 NAL unit start code (0x00000001)
		if frame[0] == 0x00 && frame[1] == 0x00 && frame[2] == 0x00 && frame[3] == 0x01 {
			nalType := frame[4] & 0x1F
			frameType := ""
			switch nalType {
			case 5:  // IDR (Instantaneous Decoder Refresh) frame
				frameType = "IDR (keyframe)"
				log.Println("✅ SUCCESS: Captured critical IDR (keyframe) - browsers can now decode the stream!")
			case 7:  // SPS (Sequence Parameter Set)
				frameType = "SPS"
			case 8:  // PPS (Picture Parameter Set)
				frameType = "PPS"
			case 1:  // Coded slice of a non-IDR picture
				frameType = "P-frame"
			case 6:  // SEI (Supplemental Enhancement Information)
				frameType = "SEI"
			default:
				frameType = fmt.Sprintf("Other (type %d)", nalType)
			}
			log.Printf("H.264 NAL Unit: type=%d (%s)", nalType, frameType)
			
			// If we captured an IDR frame, this is excellent news!
			if nalType == 5 {
				log.Println("🎉 IDR frame captured - this should allow browsers to start decoding!")
			}
		}
	}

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