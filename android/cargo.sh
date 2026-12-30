#!/bin/sh
# cargo for the android crate, run from outside the repo so no offline
# vendored-sources config applies: sh android/cargo.sh build --release
set -eu
repo="$(cd "$(dirname "$0")/.." && pwd)"
. "$repo/android/env.sh"
cmd="$1"; shift
cd /
exec cargo "$cmd" --manifest-path "$repo/crates/android/Cargo.toml" --target aarch64-linux-android "$@"
