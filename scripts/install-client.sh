#!/bin/sh
# FRP.HK client installer (Linux/macOS/BSD).
#
# Usage:
#   ./install-client.sh                       # install latest release
#   ./install-client.sh --version v0.1.0      # pin a version
#   ./install-client.sh --bin-dir ~/.local/bin
#
# The script downloads binaries from the official GitHub releases only,
# verifies the SHA-256 checksum, and never executes downloaded archives.
set -eu

REPO="gswxy/frp.hk"
BIN_DIR="/usr/local/bin"
VERSION=""
do_service=0

while [ $# -gt 0 ]; do
	case "$1" in
	--version) VERSION="$2"; shift 2 ;;
	--bin-dir) BIN_DIR="$2"; shift 2 ;;
	--service) do_service=1; shift ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
x86_64|amd64) arch=amd64 ;;
i386|i686) arch=386 ;;
aarch64|arm64) arch=arm64 ;;
armv6l) arch=armv6 ;;
armv7l|armhf) arch=arm ;;
riscv64) arch=riscv64 ;;
loongarch64) arch=loong64 ;;
mips) arch=mips ;;
mipsel) arch=mipsle ;;
mips64) arch=mips64 ;;
mips64el) arch=mips64le ;;
*) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

if [ "$os" = "darwin" ]; then os="darwin"; fi
if [ "$os" = "freebsd" ] || [ "$os" = "openbsd" ]; then :; fi
case "$os" in
linux|darwin|freebsd|openbsd) ;;
*) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

if [ -z "$VERSION" ]; then
	echo "Looking up the latest release..."
	VERSION=$(fetch_json() { :; }; command -v curl >/dev/null && \
		curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | \
		grep -o '"tag_name": *"[^"]*"' | head -1 | cut -d'"' -f4) || true
	if [ -z "$VERSION" ]; then
		echo "Could not determine the latest release (offline or rate-limited)." >&2
		echo "Pass one explicitly: $0 --version v0.1.0" >&2
		exit 1
	fi
fi
echo "Installing FRP.HK ${VERSION} (client) for ${os}/${arch}"

case "$arch" in
armv6) asset="frphk-${os}-armv6" ;;
*) asset="frphk-${os}-${arch}" ;;
esac
base="https://github.com/${REPO}/releases/download/${VERSION}"
archive="${asset}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch() {
	if command -v curl >/dev/null; then curl -fL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null; then wget -q -O "$2" "$1"
	else echo "need curl or wget" >&2; exit 1; fi
}

echo "Downloading ${archive}"
fetch "${base}/${archive}" "${tmp}/${archive}"
fetch "${base}/checksums.txt" "${tmp}/checksums.txt"

echo "Verifying SHA-256 checksum"
(cd "$tmp" && grep " ${archive}\$" checksums.txt | sha256sum -c -) || {
	echo "checksum verification FAILED; aborting" >&2; exit 1
}

tar xzf "${tmp}/${archive}" -C "$tmp"
install -m 0755 "${tmp}/${asset}/frphk-client" "${BIN_DIR}/frphk-client" 2>/dev/null || {
	echo "cannot write ${BIN_DIR}; retry with --bin-dir pointing somewhere writable" >&2
	exit 1
}
echo "Installed $(frphk-client version 2>/dev/null || echo "frphk-client") to ${BIN_DIR}/frphk-client"

echo
echo "Next steps:"
echo "  1. Open your FRP.HK server console, click 添加设备 / Add device."
echo "  2. Run the enroll command it shows you (needs a one-time token)."
if [ "$do_service" = 1 ]; then
	"${BIN_DIR}/frphk-client" service install
	"${BIN_DIR}/frphk-client" service start
	echo "Service installed and started."
fi
