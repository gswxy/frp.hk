#!/usr/bin/env bash
# Dependencies are supplied by the Android SDK and NDK. No automatic signing.
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${ANDROID_NDK_HOME:?path to Android NDK}" "${ANDROID_JAR:?path to android.jar}" "${BUILD_TOOLS:?path to SDK build tools}"
export PATH="$BUILD_TOOLS:$PATH"
src=mobile/android
out=${1:-dist/mobile}
mkdir -p "$out"
out=$(cd "$out" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
abi=${ABI:-arm64-v8a}
case "$abi" in
    arm64-v8a) arch=arm64; triple=aarch64 ;;
    x86_64) arch=amd64; triple=x86_64 ;;
    *) echo "unsupported ABI" >&2; exit 2 ;;
esac
mkdir -p "$tmp"/{classes,dex,java} "$tmp/lib/$abi"
export CGO_ENABLED=1 GOOS=android GOARCH=$arch
export CC="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/${triple}-linux-android28-clang"
export CGO_LDFLAGS="-Wl,-z,max-page-size=16384"
go build -trimpath -ldflags="-s -w" -buildmode=c-shared -o "$tmp/lib/$abi/libfrphk.so" ./mobile/bridge
aapt2 compile --dir "$src/res" -o "$tmp/res.zip"
aapt2 link -o "$tmp/package.apk" -I "$ANDROID_JAR" --manifest "$src/AndroidManifest.xml" --java "$tmp/java" "$tmp/res.zip"
javac -encoding UTF-8 -source 8 -target 8 -bootclasspath "$BUILD_TOOLS/core-lambda-stubs.jar:$ANDROID_JAR" -d "$tmp/classes" "$tmp"/java/hk/frp/mobile/*.java "$src"/src/hk/frp/mobile/*.java
jar cf "$tmp/classes.jar" -C "$tmp/classes" .
d8 --lib "$ANDROID_JAR" --min-api 28 --output "$tmp/dex" "$tmp/classes.jar"
(cd "$tmp"; cp dex/classes.dex .; zip -q package.apk classes.dex lib/$abi/libfrphk.so)
zipalign -f -P 16 4 "$tmp/package.apk" "$out/frphk-android-$arch-unsigned.apk"
zipalign -c -P 16 4 "$out/frphk-android-$arch-unsigned.apk"
