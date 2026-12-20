#!/bin/bash
# Keep the GPUI panel and its Go bridge together through single-file updates.
set -euo pipefail
cd "$(dirname "$0")"
export CGO_ENABLED=1
if [[ $(go env GOOS) != linux || $(go env GOHOSTOS) != linux || $(go env GOARCH) != "$(go env GOHOSTARCH)" ]]; then
  echo "Build Linux Atlas on a native Linux runner for the target architecture." >&2
  exit 1
fi

export CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-linux/atlas/target}"
cargo build --locked --release --manifest-path linux/atlas/Cargo.toml
bundle=internal/cli/atlas-linux.bin
trap 'rm -f "$bundle"' EXIT
strip -o "$bundle" "$CARGO_TARGET_DIR/release/proxy-router-atlas"

if [[ ${1:-} == --test ]]; then
  shift
  cargo test --locked --release --manifest-path linux/atlas/Cargo.toml
  go test -tags atlas ./internal/cli -run 'TestGPUI|TestAtlas|TestPanel|TestPreparePanelDisplay|TestRestorePanelWayland|TestTray'
fi
go build -tags atlas "$@"
