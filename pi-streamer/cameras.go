package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/blackjack/webcam"
)

// discoveredCamera is a V4L2 capture device with H.264 output.
type discoveredCamera struct {
	// DeviceID identifies the camera across reboots and device renumbering (spec section 4):
	// the /dev/v4l/by-id name if there is one (USB cameras, serial based), otherwise the V4L2
	// bus info (port or platform device).
	DeviceID string
	Path     string // /dev/videoN
	Name     string // V4L2 card name, proposed as the initial camera name
}

// videoNodes lists /dev/video* device nodes. Comparing two listings is a cheap hot-plug check.
func videoNodes() []string {
	nodes, _ := filepath.Glob("/dev/video*")
	sort.Strings(nodes)
	return nodes
}

// discoverCameras probes the given device nodes. Nodes in known (already open by a running
// capture) are reported as they are instead of being probed again.
func discoverCameras(nodes []string, known map[string]discoveredCamera) []discoveredCamera {
	byID := symlinkTargets("/dev/v4l/by-id")
	var cams []discoveredCamera
	for _, path := range nodes {
		if cam, ok := known[path]; ok {
			cams = append(cams, cam)
			continue
		}
		if cam, ok := probeCamera(path, byID); ok {
			cams = append(cams, cam)
		}
	}
	return cams
}

// probeCamera opens a node and checks for a video capture device that offers H.264. Memory to
// memory encoders (bcm2835-codec) also list H.264, but they are not capture devices, and
// webcam.Open rejects devices without the capture capability.
func probeCamera(path string, byID map[string]string) (discoveredCamera, bool) {
	cam, err := webcam.Open(path)
	if err != nil {
		return discoveredCamera{}, false
	}
	defer cam.Close()
	if _, ok := cam.GetSupportedFormats()[webcam.PixelFormat(pixFmtH264)]; !ok {
		return discoveredCamera{}, false
	}
	name, _ := cam.GetName()
	bus, _ := cam.GetBusInfo()
	id := ""
	if link, ok := byID[path]; ok {
		id = "by-id:" + link
	} else if bus != "" {
		id = "bus:" + bus
	} else {
		id = "path:" + path
	}
	name = defaultCameraName(name, bus)
	return discoveredCamera{DeviceID: id, Path: path, Name: name}, true
}

// defaultCameraName proposes the initial camera name; the owner can rename it in pi-viewer.
func defaultCameraName(card, bus string) string {
	if strings.HasPrefix(bus, "platform:bcm2835") {
		return "Raspberry Pi camera" // the card name of the Pi camera driver is "mmal service 16.1"
	}
	if card = strings.TrimSpace(card); card != "" {
		return card
	}
	return "Camera"
}

// symlinkTargets maps resolved device paths to the symlink names in dir.
func symlinkTargets(dir string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		target, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name()))
		if err == nil {
			if _, taken := out[target]; !taken {
				out[target] = e.Name()
			}
		}
	}
	return out
}
