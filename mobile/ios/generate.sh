#!/bin/sh
# Produce an unsigned, device-only Xcode project. Signing stays in Xcode.
set -eu
ios=$(CDPATH='' cd "$(dirname "$0")" && pwd)
repo=$(CDPATH='' cd "$ios/../.." && pwd)
test "$(uname -s)" = Darwin || { echo "Requires macOS and Xcode" >&2; exit 1; }
command -v xcodegen >/dev/null
xcrun --sdk iphoneos --show-sdk-path >/dev/null
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$ios"
xcrun --sdk macosx swiftc Shared/MeshPolicy.swift Tests/main.swift -o "$work/test-routes"
"$work/test-routes"
mkdir -p Generated

# Keep mobile tooling and dependency selection out of the desktop module.
cd "$work"
export GOWORK=off
export GOBIN="$work/bin"
export PATH="$GOBIN:$PATH"
version=v0.0.0-20261210021432-8278c22f72ca
go install "golang.org/x/mobile/cmd/gomobile@$version" "golang.org/x/mobile/cmd/gobind@$version"
go mod init example.com/frphk-ios
go mod edit -require=github.com/gswxy/frp.hk@v0.0.0 \
    -replace="github.com/gswxy/frp.hk=$repo" -require="golang.org/x/mobile@$version"
cp "$repo/go.sum" .
export GOFLAGS=-mod=mod
gomobile bind -target=ios/arm64 -iosversion=16.0 -trimpath \
    -o "$ios/Generated/Core.xcframework" github.com/gswxy/frp.hk/mobile/core
cd "$ios"
xcodegen generate --spec project.yml
