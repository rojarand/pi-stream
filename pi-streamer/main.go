// pi-streamer captures hardware-encoded H.264 from V4L2 cameras (for example the Raspberry Pi
// camera on /dev/video0) and streams it to authorized pi-viewer clients over WebRTC. It is the
// offerer; pi-viewer answers. The machine identity comes from pairing with pi-account-server,
// and pi-signaling-server routes the signaling (docs/TECHNICAL_SPECIFICATION.md section 3.3).
//
// Usage:
//
//	pi-streamer pair -code XXXX-XXXX [-name NAME]   pair this machine with an account (once)
//	pi-streamer [flags]                             stream
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v3"
)

// version is reported to the signaling server in hello.
var version = "dev"

const (
	defaultAccountURL = "http://127.0.0.1:8090"
	defaultStateDir   = "/var/lib/pi-stream"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "pair" {
		pairCommand(os.Args[2:])
		return
	}
	accountURL := flag.String("account-url", defaultAccountURL, "pi-account-server base URL")
	stateDir := flag.String("state-dir", defaultStateDir, "Directory holding the machine credential (machine.json)")
	maxSessions := flag.Int("max-sessions", 4, "Maximum concurrent viewer sessions (more are rejected as busy)")
	width := flag.Int("width", 640, "Video width")
	height := flag.Int("height", 480, "Video height")
	fps := flag.Int("fps", 30, "Video frames per second")
	bitrate := flag.Int("bitrate", 1_500_000, "H.264 target bitrate in bits per second")
	keyInterval := flag.Int("keyframe-interval", 0, "Frames between keyframes (default: one per second)")
	cropRight := flag.Int("crop-right", 2, "Pixels to crop from the right edge (hides the bright edge column of the Raspberry Pi camera; 0 to disable)")
	stunURL := flag.String("stun", "stun:stun.l.google.com:19302", "STUN server used when the account server sends no ICE servers (empty to disable)")
	flag.Parse()

	if *keyInterval <= 0 {
		*keyInterval = *fps
	}
	api, err := newAPI()
	if err != nil {
		log.Fatalf("Failed to create WebRTC API: %v", err)
	}
	var defaultICE []webrtc.ICEServer
	if *stunURL != "" {
		defaultICE = []webrtc.ICEServer{{URLs: []string{*stunURL}}}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	cred := waitForCredential(ctx, *stateDir)
	if ctx.Err() != nil {
		return
	}
	log.Printf("pi-streamer %s, machine %s, account server %s", version, cred.MachineID, *accountURL)
	newStreamer(streamerConfig{
		AccountURL:  *accountURL,
		StateDir:    *stateDir,
		MaxSessions: *maxSessions,
		Capture:     CaptureConfig{Width: *width, Height: *height, FPS: *fps, Bitrate: *bitrate, KeyInterval: *keyInterval, CropRight: *cropRight},
		DefaultICE:  defaultICE,
		Version:     version,
	}, api, cred).run(ctx)
}

// waitForCredential returns the stored machine credential, waiting until the machine is paired.
func waitForCredential(ctx context.Context, stateDir string) credential {
	logged := false
	for {
		cred, err := loadCredential(stateDir)
		if err == nil {
			return cred
		}
		if !logged {
			if errors.Is(err, fs.ErrNotExist) {
				log.Printf("This machine is not paired yet. Create a pairing code in pi-viewer and run: pi-streamer pair -code XXXX-XXXX")
			} else {
				log.Printf("Cannot read the machine credential: %v", err)
			}
			logged = true
		}
		select {
		case <-ctx.Done():
			return credential{}
		case <-time.After(5 * time.Second):
		}
	}
}

func pairCommand(args []string) {
	fs := flag.NewFlagSet("pair", flag.ExitOnError)
	accountURL := fs.String("account-url", defaultAccountURL, "pi-account-server base URL")
	stateDir := fs.String("state-dir", defaultStateDir, "Directory for the machine credential")
	code := fs.String("code", "", "Pairing code shown in pi-viewer (required)")
	hostname, _ := os.Hostname()
	name := fs.String("name", hostname, "Machine name shown in pi-viewer")
	force := fs.Bool("force", false, "Replace an existing credential")
	_ = fs.Parse(args)
	if *code == "" {
		fmt.Fprintln(os.Stderr, "pi-streamer pair: -code is required")
		os.Exit(2)
	}
	if _, err := loadCredential(*stateDir); err == nil && !*force {
		fmt.Fprintf(os.Stderr, "This machine is already paired (%s). Use -force to pair it again.\n", credentialPath(*stateDir))
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := newAccountClient(*accountURL).Pair(ctx, *code, *name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Pairing failed: %v\n", err)
		os.Exit(1)
	}
	if err := saveCredential(*stateDir, credential{MachineID: resp.MachineID, Credential: resp.Credential}); err != nil {
		fmt.Fprintf(os.Stderr, "Paired as machine %s, but saving the credential failed: %v\n", resp.MachineID, err)
		os.Exit(1)
	}
	fmt.Printf("Paired as machine %s (%s). Credential saved to %s.\n", resp.MachineID, *name, credentialPath(*stateDir))
}

// newAPI builds a WebRTC API that only negotiates H.264 Constrained Baseline,
// with the default interceptors (NACK retransmission, RTCP sender reports).
func newAPI() (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: h264Capability,
		PayloadType:        102,
	}, webrtc.RTPCodecTypeVideo); err != nil {
		return nil, err
	}
	registry := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(m, registry); err != nil {
		return nil, err
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(registry)), nil
}
