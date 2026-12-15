#!/usr/bin/env bash
# Build the same named pairs and archives locally or on CI, never Android/iOS.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:-dist}
version=${VERSION:-$(git describe --tags --always)}
commit=${COMMIT:-$(git rev-parse HEAD)}
date_utc=${DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
pkg=github.com/gswxy/frp.hk/internal/version
flags="-s -w -X $pkg.Version=$version -X $pkg.Commit=$commit -X $pkg.Date=$date_utc"
mkdir -p "$out"
out=$(cd "$out" && pwd)
targets=(linux/amd64 linux/386 linux/arm linux/arm64 linux/riscv64 linux/loong64
         windows/amd64 windows/386 windows/arm64 darwin/amd64 darwin/arm64
         freebsd/amd64 openbsd/arm64 linux/mips linux/mipsle linux/mips64 linux/mips64le
         freebsd/386 freebsd/arm64 openbsd/amd64)
build_target() {
    local target=$1 ext="" tags="" folder
    export GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 GOARM=7
    folder=frphk-$GOOS-$GOARCH
    if [[ $GOARCH == arm ]]; then folder=${folder}v7; fi
    if [[ $GOOS == windows ]]; then ext=.exe; fi
    case $target in
        linux/mips*|freebsd/386|freebsd/arm64|openbsd/amd64) tags=frphk_nosqlite ;;
    esac
    echo "Building $target ${tags:-sqlite}"
    # Each target runs in its own shell so the cleanup trap sees stage on failure.
    stage=$(mktemp -d "$out/.build-XXXXXXXX")
    trap 'rm -rf "$stage"' EXIT
    mkdir "$stage/$folder"
    for tool in server client; do
        "${GO:-go}" build -trimpath -tags "$tags" -ldflags "$flags" \
            -o "$stage/$folder/frphk-$tool$ext" "./cmd/frphk-$tool"
    done
    cp LICENSE NOTICE "$stage/$folder/"
    if [[ ${COMPILE_ONLY:-} != 1 ]]; then
        (cd "$stage" && tar czf "$folder.tar.gz" "$folder")
        mv "$stage/$folder.tar.gz" "$out/"
        if [[ $GOOS == windows ]]; then
            (cd "$stage" && zip -q -r "$folder.zip" "$folder")
            mv "$stage/$folder.zip" "$out/"
        fi
    fi
    mkdir -p "$out/$folder"
    mv "$stage/$folder/"* "$out/$folder/"
    rmdir "$stage/$folder" "$stage"
    trap - EXIT
}
if [[ -n ${TARGET:-} ]]; then build_target "$TARGET"; exit; fi
for target in "${targets[@]}"; do
    (build_target "$target")
done
if [[ ${COMPILE_ONLY:-} != 1 ]]; then
    (cd "$out" && sha256sum frphk-*.tar.gz frphk-*.zip > checksums.txt)
fi
