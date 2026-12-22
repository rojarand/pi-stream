// pi-signaling-server coordinates WebRTC connections between viewers and streamers. It relays
// signaling messages and never carries media (docs/TECHNICAL_SPECIFICATION.md sections 3.2, 6.4,
// 9 and 10).
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"pi-common/auth"
	"pi-common/protocol"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	publicKeys := flag.String("token-public-keys", "/etc/pi-stream/token-public.pem", "PEM file with the account server's Ed25519 public key(s)")
	flag.Parse()

	keys, err := auth.LoadPublicKeys(*publicKeys)
	if err != nil {
		log.Fatalf("token public keys: %v", err)
	}
	h := newHub(auth.NewVerifier(keys...))

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+protocol.SignalingPath, h.ServeWS)
	mux.HandleFunc("POST "+protocol.RevokeMachinePathPrefix+"{id}/revoke", h.ServeRevoke)

	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("Signaling server starting on %s", *addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
