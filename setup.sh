#!/bin/bash
set -e

echo "=========================================="
echo "    Droprcam Build & Setup Script         "
echo "=========================================="

GO_VERSION="1.20.14"

case "${1:-}" in
    "") python3 logging/configure-servers.py
        network/setup-host-usb0.sh --auto ;;
    --build-only) ;;
    --hd) ;;
    *) echo "Usage: $0 [--build-only|--hd]" >&2; exit 2 ;;
esac

# The network installer ships this init script from the checkout.
sh -n logging/S99dropcam-time

# Host toolchain only. The camera target stays linux/arm GOARM=5 below.
# Go publishes these as linux-amd64 and linux-arm64, which do not match uname -m.
case "$(uname -m)" in
    x86_64|amd64)
        GO_HOST_ARCH="amd64"
        ;;
    aarch64|arm64)
        GO_HOST_ARCH="arm64"
        ;;
    *)
        echo "[!] Unsupported host architecture: $(uname -m)"
        echo "    Need linux-amd64 or linux-arm64 to run the Go ${GO_VERSION} toolchain."
        exit 1
        ;;
esac
GO_TAR="go${GO_VERSION}.linux-${GO_HOST_ARCH}.tar.gz"

# 1. Download and extract Go 1.20 (if not already present)
if [ ! -d ".go1.20" ]; then
    echo "[+] Downloading Go ${GO_VERSION} linux-${GO_HOST_ARCH} (Required for Linux 2.6.38 kernels)..."
    wget -q "https://go.dev/dl/${GO_TAR}"
    
    echo "[+] Extracting Go..."
    tar -xzf "${GO_TAR}"
    
    echo "[+] Setting up local Go environment..."
    mv go .go1.20
    rm "${GO_TAR}"
else
    echo "[+] Go ${GO_VERSION} toolchain already exists in .go1.20"
fi

# 2. Build the Daemon
echo "[+] Compiling droprcam binary (GOARM=5 for Ambarella A5s CPU)..."

# Ensure we are using the isolated Go 1.20 binary
GO_BIN="./.go1.20/bin/go"

# Use the committed dependency graph. Building should never edit go.mod.
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=5 "$GO_BIN" build -mod=readonly -ldflags="-s -w" -o droprcam .

outputs=(droprcam)
if [[ ${1:-} != --hd ]]; then
    ssh/build-dropbear.sh
    outputs+=(build/ssh/dropbearmulti build/usb-telnet)
fi

echo "[+] Build complete!"
ls -lh "${outputs[@]}"
echo "Run ./install_to_camera.sh to deploy to the camera."
