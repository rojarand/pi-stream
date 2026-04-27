package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// VideoCapture represents a video capture device using V4L2
type VideoCapture struct {
	deviceFile *os.File
	width      int
	height     int
	fps        int
	buffInfo   []BufferInfo
	mappedBufs [][]byte
}

// BufferInfo holds information about a V4L2 buffer
type BufferInfo struct {
	index int
	addr  uintptr
	size  uint32
}

// V4L2 constants
const (
	VIDIOC_QUERYCAP  = 0x80685600
	VIDIOC_ENUM_FMT  = 0xc0cc5602
	VIDIOC_S_FMT     = 0xc0d05605
	VIDIOC_REQBUFS   = 0xc0145608
	VIDIOC_QBUF      = 0xc014560c
	VIDIOC_DQBUF     = 0xc014560b
	VIDIOC_STREAMON  = 0x4004560c
	VIDIOC_STREAMOFF = 0x4004560d
	VIDIOC_G_FMT     = 0x80d05604
	VIDIOC_QUERYBUF  = 0xc0445609
	
	V4L2_CAP_VIDEO_CAPTURE = 0x00000001
	V4L2_CAP_STREAMING     = 0x04000000
	
	V4L2_BUF_TYPE_VIDEO_CAPTURE = 1
	V4L2_MEMORY_MMAP            = 1
	
	V4L2_PIX_FMT_YUYV  = 0x56595559
	V4L2_PIX_FMT_MJPEG = 0x47504A4D
	V4L2_PIX_FMT_H264  = 0x34363248
)

// v4l2_capability represents the V4L2 capability structure
type v4l2_capability struct {
	driver       [16]byte
	card         [32]byte
	bus_info     [32]byte
	version      uint32
	capabilities uint32
	device_caps  uint32
	reserved     [32]uint32
}

// v4l2_format represents the V4L2 format structure
type v4l2_format struct {
	Type uint32
	fmt  [200]byte // Union - we'll use a fixed size to cover all possible formats
}

// v4l2_pix_format represents pixel format details
type v4l2_pix_format struct {
	width        uint32
	height       uint32
	pixelformat  uint32
	field        uint32
	bytesperline uint32
	sizeimage    uint32
	colorspace   uint32
	priv         uint32
	flags        uint32
	encoding     uint32
	plane_fmt    [64]uint32
	num_planes   uint8
	cf_bytesperline [64]uint32
	reserved     [118]uint8
}

// v4l2_requestbuffers represents the request buffers structure
type v4l2_requestbuffers struct {
	count    uint32
	Type     uint32
	memory   uint32
	reserved [2]uint32
}

// v4l2_buffer represents the V4L2 buffer structure
type v4l2_buffer struct {
	index     uint32
	Type      uint32
	bytesused uint32
	flags     uint32
	field     uint32
	timestamp struct {
		tv_sec  int64
		tv_usec int64
	}
	timecode     [20]byte
	sequence     uint32
	memory       uint32
	m_offset     uint32
	length       uint32
	input        uint32
	reserved     uint32
}

// NewVideoCapture creates a new VideoCapture instance
func NewVideoCapture(devicePath string, width, height, fps int) (*VideoCapture, error) {
	// Open the video device
	deviceFile, err := os.OpenFile(devicePath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to open video device %s: %v", devicePath, err)
	}

	capture := &VideoCapture{
		deviceFile: deviceFile,
		width:      width,
		height:     height,
		fps:        fps,
	}

	// Initialize the device
	if err := capture.initDevice(); err != nil {
		deviceFile.Close()
		return nil, err
	}

	return capture, nil
}

// initDevice initializes the video capture device
func (vc *VideoCapture) initDevice() error {
	// Check device capabilities
	var cap v4l2_capability
	if err := vc.ioctl(VIDIOC_QUERYCAP, unsafe.Pointer(&cap)); err != nil {
		return fmt.Errorf("failed to query capabilities: %v", err)
	}

	// Verify that the device supports video capture and streaming
	if (cap.capabilities&V4L2_CAP_VIDEO_CAPTURE) == 0 {
		return fmt.Errorf("device does not support video capture")
	}
	if (cap.capabilities&V4L2_CAP_STREAMING) == 0 {
		return fmt.Errorf("device does not support streaming")
	}

	// Set the format
	if err := vc.setFormat(); err != nil {
		return fmt.Errorf("failed to set format: %v", err)
	}

	// Request buffers
	if err := vc.requestBuffers(); err != nil {
		return fmt.Errorf("failed to request buffers: %v", err)
	}

	// Query buffer and mmap them
	if err := vc.queryAndMapBuffers(); err != nil {
		return fmt.Errorf("failed to map buffers: %v", err)
	}

	// Queue all buffers
	if err := vc.queueAllBuffers(); err != nil {
		return fmt.Errorf("failed to queue buffers: %v", err)
	}

	// Start streaming
	if err := vc.startStreaming(); err != nil {
		return fmt.Errorf("failed to start streaming: %v", err)
	}

	return nil
}

// setFormat sets the video format
func (vc *VideoCapture) setFormat() error {
	var format v4l2_format
	format.Type = V4L2_BUF_TYPE_VIDEO_CAPTURE

	// Set up the pixel format
	pix := (*v4l2_pix_format)(unsafe.Pointer(&format.fmt[0]))
	pix.width = uint32(vc.width)
	pix.height = uint32(vc.height)
	pix.pixelformat = V4L2_PIX_FMT_YUYV // Use YUYV format as a common format
	pix.field = 0                       // V4L2_FIELD_ANY

	if err := vc.ioctl(VIDIOC_S_FMT, unsafe.Pointer(&format)); err != nil {
		return fmt.Errorf("failed to set format: %v", err)
	}

	// Update width/height from actual format if needed
	pix = (*v4l2_pix_format)(unsafe.Pointer(&format.fmt[0]))
	vc.width = int(pix.width)
	vc.height = int(pix.height)

	return nil
}

// requestBuffers requests buffers from the device
func (vc *VideoCapture) requestBuffers() error {
	req := v4l2_requestbuffers{
		count:  4, // Request 4 buffers
		Type:   V4L2_BUF_TYPE_VIDEO_CAPTURE,
		memory: V4L2_MEMORY_MMAP,
	}

	if err := vc.ioctl(VIDIOC_REQBUFS, unsafe.Pointer(&req)); err != nil {
		return fmt.Errorf("failed to request buffers: %v", err)
	}

	if req.count < 2 {
		return fmt.Errorf("insufficient buffer memory, got %d", req.count)
	}

	// Allocate buffer info
	vc.buffInfo = make([]BufferInfo, req.count)
	for i := uint32(0); i < req.count; i++ {
		vc.buffInfo[i] = BufferInfo{index: int(i)}
	}

	return nil
}

// queryAndMapBuffers queries and memory maps the buffers
func (vc *VideoCapture) queryAndMapBuffers() error {
	for i := uint32(0); i < 4; i++ {
		buf := v4l2_buffer{
			index:  i,
			Type:   V4L2_BUF_TYPE_VIDEO_CAPTURE,
			memory: V4L2_MEMORY_MMAP,
		}

		if err := vc.ioctl(VIDIOC_QUERYBUF, unsafe.Pointer(&buf)); err != nil {
			return fmt.Errorf("failed to query buffer %d: %v", i, err)
		}

		// Memory-map the buffer
		addr, err := syscall.Mmap(
			int(vc.deviceFile.Fd()),
			int64(buf.m_offset),
			int(buf.length),
			syscall.PROT_READ|syscall.PROT_WRITE,
			syscall.MAP_SHARED,
		)
		if err != nil {
			return fmt.Errorf("failed to mmap buffer %d: %v", i, err)
		}

		vc.buffInfo[i].index = int(i)
		vc.buffInfo[i].addr = uintptr(unsafe.Pointer(&addr[0]))
		vc.buffInfo[i].size = buf.length
		vc.mappedBufs[i] = addr
	}

	return nil
}

// queueAllBuffers queues all buffers for capture
func (vc *VideoCapture) queueAllBuffers() error {
	for i := range vc.buffInfo {
		buf := v4l2_buffer{
			index:  uint32(i),
			Type:   V4L2_BUF_TYPE_VIDEO_CAPTURE,
			memory: V4L2_MEMORY_MMAP,
		}

		if err := vc.ioctl(VIDIOC_QBUF, unsafe.Pointer(&buf)); err != nil {
			return fmt.Errorf("failed to queue buffer %d: %v", i, err)
		}
	}

	return nil
}

// startStreaming starts the video stream
func (vc *VideoCapture) startStreaming() error {
	typ := uint32(V4L2_BUF_TYPE_VIDEO_CAPTURE)
	if err := vc.ioctl(VIDIOC_STREAMON, unsafe.Pointer(&typ)); err != nil {
		return fmt.Errorf("failed to start streaming: %v", err)
	}
	return nil
}

// stopStreaming stops the video stream
func (vc *VideoCapture) stopStreaming() error {
	typ := uint32(V4L2_BUF_TYPE_VIDEO_CAPTURE)
	if err := vc.ioctl(VIDIOC_STREAMOFF, unsafe.Pointer(&typ)); err != nil {
		return fmt.Errorf("failed to stop streaming: %v", err)
	}
	return nil
}

// CaptureFrame captures a single frame from the video device
func (vc *VideoCapture) CaptureFrame() ([]byte, error) {
	// Dequeue a buffer
	buf := v4l2_buffer{
		Type:   V4L2_BUF_TYPE_VIDEO_CAPTURE,
		memory: V4L2_MEMORY_MMAP,
	}

	if err := vc.ioctl(VIDIOC_DQBUF, unsafe.Pointer(&buf)); err != nil {
		return nil, fmt.Errorf("failed to dequeue buffer: %v", err)
	}

	// Copy the frame data from the mmap'd buffer
	frame := make([]byte, buf.bytesused)
	copy(frame, vc.mappedBufs[buf.index][:buf.bytesused])

	// Re-queue the buffer
	if err := vc.ioctl(VIDIOC_QBUF, unsafe.Pointer(&buf)); err != nil {
		return nil, fmt.Errorf("failed to re-queue buffer: %v", err)
	}

	return frame, nil
}

// ioctl performs an ioctl system call
func (vc *VideoCapture) ioctl(request uint32, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		vc.deviceFile.Fd(),
		uintptr(request),
		uintptr(arg),
	)
	if errno != 0 {
		return errno
	}
	return nil
}

// Close closes the video capture device
func (vc *VideoCapture) Close() error {
	// Stop streaming
	_ = vc.stopStreaming()

	// Unmap all buffers
	for i := range vc.mappedBufs {
		if vc.mappedBufs[i] != nil {
			syscall.Munmap(vc.mappedBufs[i])
		}
	}

	// Close the device file
	return vc.deviceFile.Close()
}