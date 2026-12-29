#!/usr/bin/env bash
# Runs cargo with the toolchain this repository was developed against,
# falling back to the system cargo when the local one is absent.
set -euo pipefail
cd "$(dirname "$0")"
if [[ -x ../.tools/cargo/bin/cargo ]]; then
  export RUSTUP_HOME="$PWD/../.tools/rustup"
  export CARGO_HOME="$PWD/../.tools/cargo"
  export PATH="$CARGO_HOME/bin:$PATH"
fi
exec cargo "$@"
