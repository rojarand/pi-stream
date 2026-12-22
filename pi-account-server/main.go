// pi-account-server is the authoritative source of accounts, machines, cameras and ownership.
// It issues the tokens and stream grants of pi-stream (docs/TECHNICAL_SPECIFICATION.md sections
// 3.1, 5, 6, 7 and 9.3).
package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"pi-common/auth"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "keygen" {
		keygen(os.Args[2:])
		return
	}
	addr := flag.String("addr", ":8090", "HTTP listen address")
	databaseURL := flag.String("database-url", "postgres:///pistream?host=/var/run/postgresql", "PostgreSQL connection URL")
	signingKey := flag.String("signing-key", "/etc/pi-stream/token-signing.pem", "Ed25519 private key (PEM PKCS#8) used to sign tokens")
	signalingURL := flag.String("signaling-url", "", "Public pi-signaling-server WebSocket URL handed to clients, for example ws://192.168.0.213:8080/v1/ws")
	signalingInternal := flag.String("signaling-internal-url", "http://127.0.0.1:8080", "pi-signaling-server base URL for internal calls (empty to disable)")
	stun := flag.String("stun", "stun:stun.l.google.com:19302", "Comma-separated STUN URLs handed to clients (empty for none)")
	turn := flag.String("turn", "", "Comma-separated TURN URLs (requires -turn-secret-file)")
	turnSecretFile := flag.String("turn-secret-file", "", "File with the secret shared with coturn (use-auth-secret)")
	trustProxy := flag.Bool("trust-proxy", false, "Take the client address from X-Forwarded-For for requests from loopback (behind Caddy)")
	maxConns := flag.Int("max-db-connections", 4, "Maximum PostgreSQL connections")
	flag.Parse()

	if *signalingURL == "" {
		log.Fatal("-signaling-url is required")
	}
	key, err := auth.LoadPrivateKey(*signingKey)
	if err != nil {
		log.Fatalf("signing key: %v", err)
	}
	var turnSecret string
	if *turn != "" {
		if *turnSecretFile == "" {
			log.Fatal("-turn requires -turn-secret-file")
		}
		data, err := os.ReadFile(*turnSecretFile)
		if err != nil {
			log.Fatalf("TURN secret: %v", err)
		}
		turnSecret = strings.TrimSpace(string(data))
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	store, err := openPostgres(ctx, *databaseURL, int32(*maxConns))
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.Close()

	signer := auth.NewSigner(key)
	srv := newServer(Config{
		Store:                store,
		Signer:               signer,
		Verifier:             auth.NewVerifier(key.Public().(ed25519.PublicKey)),
		SignalingURL:         *signalingURL,
		SignalingInternalURL: *signalingInternal,
		STUNURLs:             splitList(*stun),
		TURNURLs:             splitList(*turn),
		TURNSecret:           turnSecret,
		TrustProxy:           *trustProxy,
	})
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()
	log.Printf("pi-account-server listening on %s (signaling %s)", *addr, *signalingURL)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("HTTP server: %v", err)
	}
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// keygen creates the token signing key pair: `pi-account-server keygen -private P -public P`.
func keygen(args []string) {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	private := fs.String("private", "token-signing.pem", "private key output file")
	public := fs.String("public", "token-public.pem", "public key output file")
	_ = fs.Parse(args)
	if _, err := os.Stat(*private); err == nil {
		log.Fatalf("%s already exists; not overwriting", *private)
	}
	if err := auth.GenerateKeyFiles(*private, *public); err != nil {
		log.Fatalf("keygen: %v", err)
	}
	fmt.Printf("wrote %s and %s\n", *private, *public)
}
