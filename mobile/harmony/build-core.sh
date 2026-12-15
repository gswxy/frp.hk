#!/usr/bin/env bash
# The native OHOS sysroot and linker are mandatory. A desktop Linux
# libfrphk_core.so is not loadable by the phone runtime.
set -euo pipefail
cd "$(dirname "$0")"
: "${OHOS_NATIVE_HOME:?set to the SDK native directory containing llvm and sysroot}"
native=$(cd "$OHOS_NATIVE_HOME" && pwd)
export OHOS_NATIVE_HOME="$native"
for tool in clang llvm-readelf; do
    test -x "$native/llvm/bin/$tool" || { echo "Missing SDK $tool" >&2; exit 1; }
done
test -d "$native/sysroot" || { echo 'Missing OHOS sysroot' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat >"$tmp/cc" <<'CC'
#!/bin/sh
exec "$OHOS_NATIVE_HOME/llvm/bin/clang" --target=aarch64-linux-ohos \
  --sysroot="$OHOS_NATIVE_HOME/sysroot" "$@"
CC
chmod +x "$tmp/cc"
export GOOS=linux GOARCH=arm64 CGO_ENABLED=1 CC="$tmp/cc"
export CGO_LDFLAGS="-Wl,-soname,libfrphk_core.so -Wl,-z,max-page-size=16384"
go build -buildmode=c-shared -tags frphk_mobile,netgo,osusergo -trimpath \
    -ldflags="-s -w" -o "$tmp/libfrphk_core.so" ../bridge
"$native/llvm/bin/llvm-readelf" -h -d -V "$tmp/libfrphk_core.so" >"$tmp/elf.txt"
grep -q 'AArch64' "$tmp/elf.txt" || { echo 'Unexpected ABI' >&2; exit 1; }
if grep -Eq 'GLIBC_|libc\.so\.6|ld-linux|libc\.musl-x86' "$tmp/elf.txt"; then
    echo 'Incompatible host runtime dependencies' >&2
    exit 1
fi
mkdir -p libs/arm64-v8a main/cpp/generated
cp "$tmp/libfrphk_core.so" libs/arm64-v8a/
cp "$tmp/libfrphk_core.h" main/cpp/generated/
echo 'Go ABI built for the OHOS sysroot. Build libfrphk.so with DevEco before device testing.'
