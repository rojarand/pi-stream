package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	signalingURL := flag.String("signaling", "ws://localhost:8080", "Signaling server base URL")
	room := flag.String("room", "default", "Room name")
	videoDevice := flag.String("video", "/dev/video0", "V4L2 video device")
	audioDevice := flag.String("audio", "default", "ALSA audio device")
	fps := flag.Int("fps", 24, "Video FPS")
	width := flag.Int("width", 640, "Video width")
	height := flag.Int("height", 480, "Video height")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Println("=== PiStreamer ===")
	log.Printf("Signaling: %s | Room: %s", *signalingURL, *room)
	log.Printf("Video: %s %dx%d@%d", *videoDevice, *width, *height, *fps)
	log.Printf("Audio: %s", *audioDevice)

	streamer := NewPiStreamer(*signalingURL, *room, *videoDevice, *audioDevice, *fps, *width, *height)

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("Shutting down...")
		streamer.Stop()
	}()

	if err := streamer.Start(); err != nil {
		log.Fatalf("Fatal: %v", err)
	}
}
