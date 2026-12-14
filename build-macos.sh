#!/bin/bash
# Compile the SwiftUI panel into the single, self-updating Go executable.
set -euo pipefail
cd "$(dirname "$0")"
dir=internal/cli/atlas
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_ENABLED=1
arch=$(uname -m)
swiftlib=$(dirname "$(xcrun --find swiftc)")/../lib/swift/macosx
xcrun swiftc -swift-version 5 -parse-as-library -O -emit-library -static \
  -target "$arch-apple-macosx$MACOSX_DEPLOYMENT_TARGET" -module-name Atlas \
  -import-objc-header "$dir/Bridge.h" "$dir"/*.swift -o "$dir/libAtlas.a"
go run ./internal/cli/atlas/stripmodhash "$dir/libAtlas.a"
export CGO_LDFLAGS="-L$swiftlib ${CGO_LDFLAGS:-}"
# Go does not track changes to external static libraries in its build cache.
digest=$(shasum -a 256 "$dir/libAtlas.a" | cut -d' ' -f1)
export CGO_CFLAGS="-DATLAS_BUILD=0x${digest:0:12} ${CGO_CFLAGS:-}"
go build -tags atlas "$@"
