# Makefile for pi-account-server
.PHONY: build test race armv6 arm64 test-armv6 clean

BINARY_NAME = pi-account-server

build:
	go build -o $(BINARY_NAME) .

test:
	go test ./...

race:
	go test -race ./...

# Raspberry Pi 1/Zero (ARMv6, 32-bit OS) and 64-bit Raspberry Pi OS
armv6:
	GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BINARY_NAME)-armv6 .

arm64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BINARY_NAME)-arm64 .

# Test binary for running the database tests on the Pi (scripts/test-on-pi.sh)
test-armv6:
	GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 go test -c -o $(BINARY_NAME)-armv6.test .

clean:
	rm -f $(BINARY_NAME) $(BINARY_NAME)-armv6 $(BINARY_NAME)-arm64 $(BINARY_NAME)-armv6.test
