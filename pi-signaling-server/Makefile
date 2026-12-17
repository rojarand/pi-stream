# Build for current platform
go build -o signaling-server

# Build for ARM64 (e.g., Raspberry Pi, Apple Silicon, ARM servers)
GOOS=linux GOARCH=arm64 go build -o signaling-server-arm64

# Build for ARMv7 (e.g., Raspberry Pi 3, older ARM devices)
GOOS=linux GOARCH=arm GOARM=7 go build -o signaling-server-armv7

# Run tests
go test -v

# Run tests with race detector
go test -race -v
