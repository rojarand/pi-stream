# Makefile for play-from-disk2
.PHONY: build run clean help pi pi64 x86_64

# Dependencies
GO = go
GOPATH ?= $(shell $(GO) env GOPATH)

# Application
APP_NAME = play-from-disk2
BINARY_NAME = $(APP_NAME)

# Directories
SOURCES = $(wildcard *.go)
BUILD_DIR = build

# ARM compilation variables
GOOS ?= linux
GOARCH ?= arm
GOARM ?= 6

help:
	@echo 'Management commands for play-from-disk2:'
	@echo ''
	@echo '  build    - Compile the application for current platform'
	@echo '  run      - Run the application (requires output.ivf file)'
	@echo '  clean    - Remove built binaries'
	@echo '  pi       - Cross-compile for Raspberry Pi (ARMv6, 32-bit)'
	@echo '  pi64     - Cross-compile for Raspberry Pi 64-bit'
	@echo '  x86_64   - Cross-compile for Linux x86_64'

build: $(BINARY_NAME)

$(BINARY_NAME): $(SOURCES)
	@echo "Building $(APP_NAME)..."
	$(GO) build -o $@ .

# Cross-compile for Raspberry Pi (ARMv6, 32-bit)
pi:
	GOOS=$(GOOS) GOARCH=arm GOARM=$(GOARM) CGO_ENABLED=0 go build -o $(BINARY_NAME) -ldflags="-s -w" .

# Cross-compile for Raspberry Pi 64-bit
pi64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o $(BINARY_NAME)-arm64 -ldflags="-s -w" .

# Cross-compile for Linux x86_64
x86_64:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o $(BINARY_NAME)-linux-amd64 -ldflags="-s -w" .

run: $(BINARY_NAME)
	@if [ ! -f "output.ivf" ]; then \
		echo "ERROR: output.ivf not found. Please create a VP8 IVF video file first."; \
		exit 1; \
	fi
	@echo "Running $(APP_NAME)... Press Ctrl+C to stop."
	./$(BINARY_NAME)

serve:
	@echo "Starting HTTP server on localhost:8081..."
	$(GO) run server.go

clean:
	@echo "Cleaning up..."
	rm -f $(BINARY_NAME) $(BINARY_NAME)-arm64 $(BINARY_NAME)-linux-amd64
	rm -rf $(BUILD_DIR)

# Run the entire flow: build, then run
all: build run