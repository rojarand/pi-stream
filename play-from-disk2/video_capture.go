package main

import (
	"fmt"
	"log"
	"os"
	"syscall"
	"unsafe"
	"golang.org/x/sys/unix"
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
	VIDIOC_S_FMT     = 0xc0cc5605 //0xC0D05605 //0xc0d05605
	VIDIOC_REQBUFS   = 0xc0145608
	VIDIOC_QBUF      = 0xc014560c
	VIDIOC_DQBUF     = 0xc014560b
	VIDIOC_STREAMON  = 0x4004560c
	VIDIOC_STREAMOFF = 0x4004560d
	VIDIOC_G_FMT     = 0xC0CC5604 //0x80d05604
	VIDIOC_QUERYBUF  = 0xc0445609

	V4L2_CAP_VIDEO_CAPTURE = 0x00000001
	V4L2_CAP_STREAMING     = 0x04000000

	V4L2_BUF_TYPE_VIDEO_CAPTURE = 1
	V4L2_MEMORY_MMAP            = 1

	V4L2_PIX_FMT_YUYV  = 0x56595559
	V4L2_PIX_FMT_MJPEG = 0x47504A4D
	V4L2_PIX_FMT_H264  = 0x34363248

	// V4L2 field constants (from videodev2.h)
	V4L2_FIELD_ANY           = 0
	V4L2_FIELD_TOP           = 1
	V4L2_FIELD_BOTTOM        = 2
	V4L2_FIELD_INTERLACED    = 3
	V4L2_FIELD_SEQ_TB        = 4
	V4L2_FIELD_SEQ_BT        = 5
	V4L2_FIELD_ALTERNATE     = 6
	V4L2_FIELD_PROGRESSIVE   = 9
	V4L2_FIELD_INTERLACED_TB = 7
	V4L2_FIELD_INTERLACED_BT = 8
	V4L2_FIELD_NONE          = V4L2_FIELD_PROGRESSIVE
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
	Type uint32 // This corresponds to the 'type' field in C (avoiding reserved word)
	fmt  v4l2_format_data
}

// v4l2_format_data represents the union part of the v4l2_format structure
type v4l2_format_data struct {
	pix v4l2_pix_format
}

// v4l2_pix_format represents pixel format details (packed layout to match C struct)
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
	_reserved    [115]uint8 // Adjusted size to match total structure size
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
	timecode [20]byte
	sequence uint32
	memory   uint32
	m_offset uint32
	length   uint32
	input    uint32
	reserved uint32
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
	if (cap.capabilities & V4L2_CAP_VIDEO_CAPTURE) == 0 {
		return fmt.Errorf("device does not support video capture")
	}
	if (cap.capabilities & V4L2_CAP_STREAMING) == 0 {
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
	// First, try to get the current format settings
	var currentFormat v4l2_format
	currentFormat.Type = V4L2_BUF_TYPE_VIDEO_CAPTURE

	if err := vc.ioctl(VIDIOC_G_FMT, unsafe.Pointer(&currentFormat)); err != nil {
		log.Printf("Could not get current format: %v", err)

		// According to the V4L2 video capture device initialization specification,
		// if both S_FMT and G_FMT fail, the device is unavailable, not misconfigured
		// Perform system-level checks
		log.Println("Performing system-level diagnostics...")
		log.Println("Please run these commands to diagnose:")
		log.Println("  ls -la /dev/video*")
		log.Println("  v4l2-ctl --list-devices")
		log.Println("  fuser -v /dev/video0")
		log.Println("  lsmod | grep v4l2")
		log.Println("  raspi-config (to enable camera interface if using Raspberry Pi)")

		return fmt.Errorf("camera device unavailable - get format ioctl failed: %v", err)
	} else {
		// Print the current format settings in HEX
		currentFormatBytes := (*(*[256]byte)(unsafe.Pointer(&currentFormat)))[:]
		log.Printf("Current format settings (HEX): % x", currentFormatBytes[:48])
	}

	// Try first with the exact parameters that worked in the successful C program
	pixelFormats := []uint32{V4L2_PIX_FMT_YUYV, V4L2_PIX_FMT_MJPEG, V4L2_PIX_FMT_H264}

	for _, pixFmtVal := range pixelFormats {
		// Create the format structure as a byte array to allow direct byte manipulation
		var formatBytes [200]byte // Size of v4l2_format structure

		// Set Type (bytes 0-3)
		formatBytes[0] = 1
		formatBytes[1] = 0
		formatBytes[2] = 0
		formatBytes[3] = 0

		// Set width (bytes 4-7)
		widthBytes := *(*[4]byte)(unsafe.Pointer(&(*(*uint32)(unsafe.Pointer(&vc.width)))))
		formatBytes[4], formatBytes[5], formatBytes[6], formatBytes[7] = widthBytes[0], widthBytes[1], widthBytes[2], widthBytes[3]

		// Set height (bytes 8-11)
		heightBytes := *(*[4]byte)(unsafe.Pointer(&(*(*uint32)(unsafe.Pointer(&vc.height)))))
		formatBytes[8], formatBytes[9], formatBytes[10], formatBytes[11] = heightBytes[0], heightBytes[1], heightBytes[2], heightBytes[3]

		// Set pixelformat (bytes 12-15)
		pixFmtBytes := *(*[4]byte)(unsafe.Pointer(&pixFmtVal))
		formatBytes[12], formatBytes[13], formatBytes[14], formatBytes[15] = pixFmtBytes[0], pixFmtBytes[1], pixFmtBytes[2], pixFmtBytes[3]

		// Set field (bytes 16-19) - using value 1 from successful C program
		fieldValue := uint32(1)
		fieldBytes := *(*[4]byte)(unsafe.Pointer(&fieldValue))
		formatBytes[16], formatBytes[17], formatBytes[18], formatBytes[19] = fieldBytes[0], fieldBytes[1], fieldBytes[2], fieldBytes[3]

		// Set bytesperline (bytes 20-23) - width * 2 for YUYV
		bytesPerLine := uint32(vc.width * 2)
		bplBytes := *(*[4]byte)(unsafe.Pointer(&bytesPerLine))
		formatBytes[20], formatBytes[21], formatBytes[22], formatBytes[23] = bplBytes[0], bplBytes[1], bplBytes[2], bplBytes[3]

		// Set sizeimage (bytes 24-27) - 0 to let driver calculate
		sizeImageValue := uint32(0)
		siBytes := *(*[4]byte)(unsafe.Pointer(&sizeImageValue))
		formatBytes[24], formatBytes[25], formatBytes[26], formatBytes[27] = siBytes[0], siBytes[1], siBytes[2], siBytes[3]

		// Set colorspace (bytes 28-31) - 1 (V4L2_COLORSPACE_DEFAULT)
		colorSpaceValue := uint32(1)
		csBytes := *(*[4]byte)(unsafe.Pointer(&colorSpaceValue))
		formatBytes[28], formatBytes[29], formatBytes[30], formatBytes[31] = csBytes[0], csBytes[1], csBytes[2], csBytes[3]

		// Set priv (bytes 32-35) - 1
		privValue := uint32(1)
		privBytes := *(*[4]byte)(unsafe.Pointer(&privValue))
		formatBytes[32], formatBytes[33], formatBytes[34], formatBytes[35] = privBytes[0], privBytes[1], privBytes[2], privBytes[3]

		// Now, according to the specification, directly hardcode the magic bytes at positions 36-39
		// The successful C program had: fe ca ed fe at positions 36-39
		// This corresponds to what should be the flags field in the C struct
		formatBytes[36] = 0xfe // byte 0 of flags field
		formatBytes[37] = 0xca // byte 1 of flags field
		formatBytes[38] = 0xed // byte 2 of flags field
		formatBytes[39] = 0xfe // byte 3 of flags field

		// Set encoding (bytes 40-43) - 0
		//encodingValue := uint32(0)
		//encodingBytes := *(*[4]byte)(unsafe.Pointer(&encodingValue))
		//formatBytes[40], formatBytes[41], formatBytes[42], formatBytes[43] = encodingBytes[0], encodingBytes[1], encodingBytes[2], encodingBytes[3]

		log.Printf("Format structure bytes for pixelformat=%d (HEX): % x", pixFmtVal, formatBytes[:48])

		// Cast the byte array back to v4l2_format for the ioctl call
		format := (*v4l2_format)(unsafe.Pointer(&formatBytes[0]))

		err := vc.ioctl2(VIDIOC_S_FMT, unsafe.Pointer(format))
		if err != nil {
			log.Printf("Primary attempt with pixel format %d failed: %v", pixFmtVal, err)
			continue // Try next pixel format
		} else {
			log.Printf("Successfully set format with pixel format %d", pixFmtVal)
			// Update width/height from actual format if needed
			pix := &format.fmt.pix
			vc.width = int(pix.width)
			vc.height = int(pix.height)
			return nil
		}
	}

	// If all attempts fail, try the fallback approach
	log.Println("Trying to get current format and reuse it...")

	// Get current format
	var format v4l2_format
	format.Type = V4L2_BUF_TYPE_VIDEO_CAPTURE

	if err := vc.ioctl(VIDIOC_G_FMT, unsafe.Pointer(&format)); err != nil {
		log.Printf("Failed to get current format: %v", err)

		// According to the V4L2 video capture device initialization specification,
		// if both S_FMT and G_FMT fail, the device is unavailable, not misconfigured
		return fmt.Errorf("camera device unavailable - both set format and get format ioctls failed: %v", err)
	}

	// Update dimensions in the retrieved format
	pix := &format.fmt.pix
	pix.width = uint32(vc.width)
	pix.height = uint32(vc.height)
	pix.pixelformat = V4L2_PIX_FMT_YUYV // Keep this as default if possible

	// Zero out reserved parts
	for i := range pix.plane_fmt {
		pix.plane_fmt[i] = 0
	}
	pix.num_planes = 0
	for i := range pix._reserved {
		pix._reserved[i] = 0
	}

	// Try setting the format with adjusted dimensions but preserved field value
	if err := vc.ioctl(VIDIOC_S_FMT, unsafe.Pointer(&format)); err != nil {
		log.Printf("Fallback attempt also failed: %v", err)
		return fmt.Errorf("failed to set format after all attempts")
	}

	log.Printf("Successfully set format using fallback approach")

	// Update width/height from actual format if needed
	pix = &format.fmt.pix
	vc.width = int(pix.width)
	vc.height = int(pix.height)

	return nil
}

func (vc *VideoCapture) ioctl2(request uint32, arg unsafe.Pointer) error {
	log.Printf("ioctl2 request: 0x%x", request)
	_, _, errno := unix.Syscall(
		unix.SYS_IOCTL,
		vc.deviceFile.Fd(),
		uintptr(request),
		uintptr(arg),
	)
	if errno != 0 {
		return errno
	}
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
	// Initialize the mappedBufs slice to hold all our buffers
	vc.mappedBufs = make([][]byte, len(vc.buffInfo))

	for i := uint32(0); i < uint32(len(vc.buffInfo)); i++ {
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
	log.Printf("ioctl request: 0x%x", request)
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
