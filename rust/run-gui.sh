#!/usr/bin/env bash
# Builds and runs the GPUI app. Set SWIFTSHADER to the directory holding
# vk_swiftshader_icd.json on machines without a GPU (/dev/dri).
set -euo pipefail
cd "$(dirname "$0")"
if [[ -x ../.tools/cargo/bin/cargo ]]; then
  export RUSTUP_HOME="$PWD/../.tools/rustup"
  export CARGO_HOME="$PWD/../.tools/cargo"
  export PATH="$CARGO_HOME/bin:$PATH"
fi
cargo build -p proxy-router-app
if [[ -n "${SWIFTSHADER:-}" ]]; then
  export VK_ICD_FILENAMES="$SWIFTSHADER/vk_swiftshader_icd.json"
  export LD_LIBRARY_PATH="$SWIFTSHADER${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  # SwiftShader's Wayland surface support is incomplete; use XWayland.
  unset WAYLAND_DISPLAY
fi
exec ./target/debug/proxy-router-gui "$@"
