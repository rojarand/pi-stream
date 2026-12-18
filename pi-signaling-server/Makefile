# Makefile for pi-signaling-server
.PHONY: build run test race arm64 armv7 armv6 clean

BINARY_NAME = pi-signaling-server
ADDR ?= :8080

build:
	go build -o $(BINARY_NAME) .

run: build
	./$(BINARY_NAME) -addr $(ADDR)

test:
	go test -v ./...

race:
	go test -race -v ./...

# Linux ARM64 (e.g. Raspberry Pi 4/5 64-bit, ARM servers)
arm64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o $(BINARY_NAME)-arm64 .

# Linux ARMv7 (e.g. Raspberry Pi 2/3 32-bit)
armv6:
	GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0 go build -o $(BINARY_NAME)-armv6 .

armv7:
	GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o $(BINARY_NAME)-armv7 .

clean:
	rm -f $(BINARY_NAME) $(BINARY_NAME)-arm64 $(BINARY_NAME)-armv7
