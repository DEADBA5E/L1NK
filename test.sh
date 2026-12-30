#!/bin/sh
# DEADL1NK gate: the Go code (god), the Rust deck logic (cargo test on this
# host), and the Android app (android/build.sh). This is the repo's test.
set -e
cd "$(dirname "$0")" || exit 1

export PATH="$(go env GOPATH)/bin:$HOME/.cargo/bin:$PATH"

# The Go gate, as CI runs it.
go install tool
god vet
god contract check
god test

# The Android app's own logic (deck view), unit-tested on this host.
(cd crates/android && cargo test)

# The Android app must build: the APK from prodjlink + egui.
sh android/build.sh
