BINARY=pi-stream
GOOS?=linux
GOARCH?=arm
GOARM?=6

.PHONY: all build clean pi pi64 x86_64

# Build for current OS/arch
all: build

build:
	go build -o $(BINARY) -ldflags="-s -w" .

# Cross-compile for Raspberry Pi (ARMv6, 32-bit)
pi:
	GOOS=$(GOOS) GOARCH=arm GOARM=$(GOARM) go build -o $(BINARY) -ldflags="-s -w" .

# Cross-compile for Raspberry Pi 64-bit
pi64:
	GOOS=linux GOARCH=arm64 go build -o $(BINARY)-arm64 -ldflags="-s -w" .

# Cross-compile for Linux x86_64
x86_64:
	GOOS=linux GOARCH=amd64 go build -o $(BINARY)-linux-amd64 -ldflags="-s -w" .

# Install on a running Pi (requires ssh access)
install: pi
	scp $(BINARY) pi@raspberrypi:~/
	ssh pi@raspberrypi "chmod +x ~/$(BINARY)"

# Run locally (for dev testing)
run: build
	sudo ./$(BINARY)

clean:
	rm -f $(BINARY) $(BINARY)-arm64 $(BINARY)-linux-amd64
