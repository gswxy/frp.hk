#!/usr/bin/env bash
# Linux smoke tests. Only the module registration shim uses Node headers.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
node_include=${NODE_INCLUDE:-/usr/include/node}
CXX=${CXX:-c++}
CGO_ENABLED=1 go build -buildmode=c-shared -tags frphk_mobile -trimpath -o "$tmp/libfrphk_core.so" ../bridge
common=(-Wall -Wextra -Werror -pthread -std=c++17 -I"$tmp" -Imain/cpp)
"$CXX" "${common[@]}" main/cpp/pump.cpp tests/pump_test.cpp -o "$tmp/pump-test"
"$tmp/pump-test"
echo 'Packet pump, descriptor ownership and shutdown checks passed'
"$CXX" "${common[@]}" -DFRPHK_HOST_TEST -I"$node_include" -fPIC -shared \
    main/cpp/{mesh_napi,pump}.cpp -L"$tmp" -lfrphk_core -Wl,-rpath,'$ORIGIN' -o "$tmp/frphk.node"
cp main/ets/mesh/Policy.ets "$tmp/Policy.ts"
(cd "$tmp"; tsc --strict --target ES2020 --module commonjs Policy.ts)
node tests/host.cjs "$tmp"
