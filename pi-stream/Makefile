BINARY=pi-stream
GOOS?=linux
GOARCH?=arm
GOARM?=6

.PHONY: all build clean pi

# Build for current OS/arch
all: build

build:
	go build -o $(BINARY) -ldflags="-s -w" .

# Cross-compile for Raspberry Pi (ARMv7, 32-bit)
pi:
	GOOS=$(GOOS) GOARCH=arm GOARM=$(GOARM) go build -o $(BINARY) -ldflags="-s -w" .

# Cross-compile for Raspberry Pi 64-bit
pi64:
	GOOS=linux GOARCH=arm64 go build -o $(BINARY)-arm64 -ldflags="-s -w" .

# Install on a running Pi (requires ssh access)
install: pi
	scp $(BINARY) pi@raspberrypi:~/
	ssh pi@raspberrypi "chmod +x ~/$(BINARY)"

# Run locally (for dev testing)
run: build
	sudo ./$(BINARY)

clean:
	rm -f $(BINARY) $(BINARY)-arm64
