package main

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/blackjack/webcam"
)

// V4L2 pixel formats (fourcc, little endian).
const (
	pixFmtH264 = 0x34363248 // "H264"
)

// V4L2 control IDs used to configure the hardware H.264 encoder. The IDs are
// the standard V4L2 codec class controls exposed by the Raspberry Pi
// bcm2835-v4l2 (mmal) camera driver; see `v4l2-ctl -d /dev/video0 -l`.
const (
	ctrlVideoBitrate         = 0x009909cf // V4L2_CID_MPEG_VIDEO_BITRATE
	ctrlRepeatSequenceHeader = 0x009909e2 // V4L2_CID_MPEG_VIDEO_REPEAT_SEQ_HEADER
	ctrlForceKeyFrame        = 0x009909e5 // V4L2_CID_MPEG_VIDEO_FORCE_KEY_FRAME
	ctrlH264IFramePeriod     = 0x00990a66 // V4L2_CID_MPEG_VIDEO_H264_I_PERIOD
	ctrlH264Level            = 0x00990a67 // V4L2_CID_MPEG_VIDEO_H264_LEVEL
	ctrlH264Profile          = 0x00990a6b // V4L2_CID_MPEG_VIDEO_H264_PROFILE
)

// Menu values for the profile/level controls. Constrained Baseline at level
// 3.1 matches the profile-level-id 42e01f we advertise in SDP and is
// decodable by every browser, including iOS Safari.
const (
	h264ProfileConstrainedBaseline = 1           // V4L2_MPEG_VIDEO_H264_PROFILE_CONSTRAINED_BASELINE
	h264Level31                    = 9           // V4L2_MPEG_VIDEO_H264_LEVEL_3_1
	minKeyFrameRequestGap          = time.Second // spec section 8.3: at most one forced keyframe per second
	frameWaitTimeoutSec            = 5
	// The reader goroutine only copies buffers, so a few are enough. The
	// library default (256) would hide many seconds of latency.
	v4l2BufferCount = 8
)

// H.264 NAL unit types we care about.
const (
	nalSlice = 1
	nalIDR   = 5
	nalSPS   = 7
	nalPPS   = 8
)

// Frame is one encoded H.264 access unit (Annex-B byte stream).
type Frame struct {
	Data       []byte
	IsKeyFrame bool // contains an IDR slice
	HasParams  bool // contains SPS and PPS
	Captured   time.Time
}

// CaptureConfig describes the camera and encoder settings.
type CaptureConfig struct {
	Device      string
	Width       int
	Height      int
	FPS         int
	Bitrate     int // bits per second
	KeyInterval int // frames between IDR frames
	CropRight   int // pixels to crop from the right edge via the SPS
}

// VideoCapture reads hardware-encoded H.264 from a V4L2 device.
type VideoCapture struct {
	cam *webcam.Webcam
	cfg CaptureConfig

	keyMu          sync.Mutex
	lastKeyRequest time.Time

	// SPS/PPS seen last on the stream. Used to make sure every keyframe we
	// hand out is self-contained, even if the encoder only emitted the
	// parameter sets once.
	sps, pps []byte
	// Parameter-set/SEI-only buffers are held back and merged into the next
	// picture so that each Frame maps to exactly one RTP timestamp.
	pending []byte
}

// NewVideoCapture opens the device, configures the H.264 encoder and starts
// streaming.
func NewVideoCapture(cfg CaptureConfig) (*VideoCapture, error) {
	cam, err := webcam.Open(cfg.Device)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", cfg.Device, err)
	}
	vc := &VideoCapture{cam: cam, cfg: cfg}
	if err := vc.configure(); err != nil {
		cam.Close()
		return nil, err
	}
	return vc, nil
}

func (vc *VideoCapture) configure() error {
	cam := vc.cam
	if _, ok := cam.GetSupportedFormats()[webcam.PixelFormat(pixFmtH264)]; !ok {
		return errors.New("device does not support H264 output (a camera with a hardware H.264 encoder is required)")
	}

	f, w, h, err := cam.SetImageFormat(webcam.PixelFormat(pixFmtH264), uint32(vc.cfg.Width), uint32(vc.cfg.Height))
	if err != nil {
		return fmt.Errorf("set image format: %w", err)
	}
	if uint32(f) != pixFmtH264 {
		return fmt.Errorf("driver selected format 0x%08x instead of H264", uint32(f))
	}
	vc.cfg.Width, vc.cfg.Height = int(w), int(h)

	if err := cam.SetFramerate(float32(vc.cfg.FPS)); err != nil {
		return fmt.Errorf("set framerate: %w", err)
	}

	// Encoder controls. Profile and level must be set before streaming
	// starts. Failures are logged but not fatal so that other V4L2 H.264
	// cameras that lack some controls still work.
	controls := []struct {
		name  string
		id    webcam.ControlID
		value int32
	}{
		{"h264_profile (constrained baseline)", ctrlH264Profile, h264ProfileConstrainedBaseline},
		{"h264_level (3.1)", ctrlH264Level, h264Level31},
		{"video_bitrate", ctrlVideoBitrate, int32(vc.cfg.Bitrate)},
		{"h264_i_frame_period", ctrlH264IFramePeriod, int32(vc.cfg.KeyInterval)},
		{"repeat_sequence_header", ctrlRepeatSequenceHeader, 1},
	}
	for _, c := range controls {
		if err := cam.SetControl(c.id, c.value); err != nil {
			log.Printf("warning: could not set %s=%d: %v", c.name, c.value, err)
		}
	}

	if err := cam.SetBufferCount(v4l2BufferCount); err != nil {
		return fmt.Errorf("set buffer count: %w", err)
	}
	if err := cam.StartStreaming(); err != nil {
		return fmt.Errorf("start streaming: %w", err)
	}
	log.Printf("Camera %s streaming H264 %dx%d@%dfps, bitrate=%d, keyframe every %d frames",
		vc.cfg.Device, vc.cfg.Width, vc.cfg.Height, vc.cfg.FPS, vc.cfg.Bitrate, vc.cfg.KeyInterval)
	return nil
}

// RequestKeyFrame asks the encoder to emit an IDR frame as soon as possible.
// Requests are rate limited because browsers may send bursts of PLIs.
func (vc *VideoCapture) RequestKeyFrame() {
	vc.keyMu.Lock()
	defer vc.keyMu.Unlock()
	if time.Since(vc.lastKeyRequest) < minKeyFrameRequestGap {
		return
	}
	vc.lastKeyRequest = time.Now()
	if err := vc.cam.SetControl(ctrlForceKeyFrame, 1); err != nil {
		log.Printf("warning: force keyframe failed: %v", err)
	}
}

// Run reads frames until an unrecoverable error occurs and calls onFrame for
// every encoded picture. It must be called from a single goroutine.
func (vc *VideoCapture) Run(onFrame func(Frame)) error {
	for {
		err := vc.cam.WaitForFrame(frameWaitTimeoutSec)
		if err != nil {
			var timeout *webcam.Timeout
			if errors.As(err, &timeout) {
				log.Printf("warning: no frame from camera for %ds", frameWaitTimeoutSec)
				continue
			}
			return fmt.Errorf("wait for frame: %w", err)
		}

		// GetFrame/ReleaseFrame (instead of ReadFrame) guarantees the
		// driver does not overwrite the mmap buffer while we copy it.
		buf, index, err := vc.cam.GetFrame()
		if err != nil {
			return fmt.Errorf("dequeue frame: %w", err)
		}
		captured := time.Now()
		data := make([]byte, len(buf))
		copy(data, buf)
		if err := vc.cam.ReleaseFrame(index); err != nil {
			return fmt.Errorf("release frame: %w", err)
		}
		if len(data) == 0 {
			continue
		}

		if frame, ok := vc.assemble(data, captured); ok {
			onFrame(frame)
		}
	}
}

// assemble inspects one V4L2 buffer and turns it into a complete Frame.
// Buffers carrying only parameter sets are buffered until the next picture.
func (vc *VideoCapture) assemble(data []byte, captured time.Time) (Frame, bool) {
	var hasPicture, hasIDR, hasSPS, hasPPS bool
	nals := splitNALs(data)
	for i, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 0x1f {
		case nalSlice:
			hasPicture = true
		case nalIDR:
			hasPicture, hasIDR = true, true
		case nalSPS:
			hasSPS = true
			if vc.cfg.CropRight > 0 {
				cropped, err := cropSPSRight(nal, vc.cfg.CropRight)
				if err != nil {
					log.Printf("warning: cannot crop SPS (%v); disabling -crop-right", err)
					vc.cfg.CropRight = 0
				} else {
					nals[i] = cropped
					nal = cropped
				}
			}
			vc.sps = append(vc.sps[:0], nal...)
		case nalPPS:
			hasPPS = true
			vc.pps = append(vc.pps[:0], nal...)
		}
	}
	if hasSPS && vc.cfg.CropRight > 0 {
		data = joinNALs(nals)
	}

	if !hasPicture {
		vc.pending = append(vc.pending, data...)
		return Frame{}, false
	}
	if len(vc.pending) > 0 {
		data = append(vc.pending, data...)
		vc.pending = nil
		hasSPS, hasPPS = true, true // pending only ever holds parameter sets/SEI
	}
	if hasIDR && !(hasSPS && hasPPS) && vc.sps != nil && vc.pps != nil {
		data = append(joinNALs([][]byte{vc.sps, vc.pps}), data...)
		hasSPS, hasPPS = true, true
	}
	return Frame{Data: data, IsKeyFrame: hasIDR, HasParams: hasSPS && hasPPS, Captured: captured}, true
}

// joinNALs builds an Annex-B buffer with 4-byte start codes.
func joinNALs(nals [][]byte) []byte {
	size := 0
	for _, n := range nals {
		size += 4 + len(n)
	}
	out := make([]byte, 0, size)
	for _, n := range nals {
		out = append(out, 0, 0, 0, 1)
		out = append(out, n...)
	}
	return out
}

// splitNALs returns the NAL units (without start codes) of an Annex-B buffer.
func splitNALs(b []byte) [][]byte {
	var nals [][]byte
	start := -1
	i := 0
	for i+2 < len(b) {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			if start >= 0 {
				end := i
				if end > start && b[end-1] == 0 { // 4-byte start code
					end--
				}
				nals = append(nals, b[start:end])
			}
			i += 3
			start = i
			continue
		}
		i++
	}
	if start >= 0 && start < len(b) {
		nals = append(nals, b[start:])
	}
	return nals
}

// Close stops streaming and releases the device.
func (vc *VideoCapture) Close() error {
	_ = vc.cam.StopStreaming()
	return vc.cam.Close()
}
