#!/bin/sh
# FRP.HK server installer (Linux/BSD servers).
#
# Downloads the server binary from official GitHub releases, verifies the
# checksum, writes a starter config and optionally registers a systemd
# service. See docs/deploy-server.md for the full walkthrough.
set -eu

REPO="gswxy/frp.hk"
BIN_DIR="/usr/local/bin"
CONFIG_DIR="/etc/frphk"
DATA_DIR="/var/lib/frphk"
VERSION=""

while [ $# -gt 0 ]; do
	case "$1" in
	--version) VERSION="$2"; shift 2 ;;
	--bin-dir) BIN_DIR="$2"; shift 2 ;;
	*) echo "unknown option: $1" >&2; exit 2 ;;
	esac
done

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
x86_64|amd64) arch=amd64 ;;
i386|i686) arch=386 ;;
aarch64|arm64) arch=arm64 ;;
armv7l) arch=arm; extra_arm=7 ;;
riscv64) arch=riscv64 ;;
loongarch64) arch=loong64 ;;
*) echo "unsupported architecture for the server: $(uname -m)" >&2
   echo "note: MIPS targets use the file-storage build; pick the archive manually." >&2
   exit 1 ;;
esac

case "$os" in
linux|freebsd|openbsd) ;;
*) echo "unsupported OS: $(uname -s)" >&2; exit 1 ;;
esac

if [ -z "$VERSION" ]; then
	VERSION=$(command -v curl >/dev/null && \
		curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | \
		grep -o '"tag_name": *"[^"]*"' | head -1 | cut -d'"' -f4) || true
	[ -n "$VERSION" ] || { echo "cannot detect latest release; pass --version" >&2; exit 1; }
fi
echo "Installing FRP.HK ${VERSION} (server) for ${os}/${arch}"

asset="frphk-${os}-${arch}"
base="https://github.com/${REPO}/releases/download/${VERSION}"
archive="${asset}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch() {
	if command -v curl >/dev/null; then curl -fL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null; then wget -q -O "$2" "$1"
	else echo "need curl or wget" >&2; exit 1; fi
}

fetch "${base}/${archive}" "${tmp}/${archive}"
fetch "${base}/checksums.txt" "${tmp}/checksums.txt"
(cd "$tmp" && grep " ${archive}\$" checksums.txt | sha256sum -c -) || {
	echo "checksum verification FAILED; aborting" >&2; exit 1
}
tar xzf "${tmp}/${archive}" -C "$tmp"
install -m 0755 "${tmp}/${asset}/frphk-server" "${BIN_DIR}/frphk-server"

mkdir -p "$CONFIG_DIR" "$DATA_DIR"
if [ ! -f "${CONFIG_DIR}/server.toml" ]; then
	printf '[server]\nbind = "0.0.0.0:7000"\nweb_bind = "0.0.0.0:7400"\nvhost_http_bind = ""\nvhost_https_bind = ""\ndata_dir = "%s"\nsubdomain_host = ""\ntcp_port_range = [10000, 30000]\nudp_port_range = [10000, 30000]\n\n[log]\nlevel = "info"\n' "$DATA_DIR" \
		> "${CONFIG_DIR}/server.toml"
	echo "Starter config written: ${CONFIG_DIR}/server.toml"
fi

if command -v systemctl >/dev/null && [ -d /run/systemd/system ]; then
	cat > /etc/systemd/system/frphk-server.service <<'UNIT'
[Unit]
Description=FRP.HK Server
Documentation=https://github.com/gswxy/frp.hk
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/frphk-server run
Restart=always
RestartSec=5
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
UNIT
	systemctl daemon-reload
	systemctl enable --now frphk-server
	echo "systemd service installed and started."
	echo
	echo "Next: open http://<this-server>:7400 and complete setup."
	echo "The one-time setup code is in the service log:"
	echo "  journalctl -u frphk-server | grep setup_code"
else
	echo "systemd not detected; start manually:"
	echo "  ${BIN_DIR}/frphk-server run"
fi
