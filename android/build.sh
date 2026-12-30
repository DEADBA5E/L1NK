#!/bin/sh
# Build DEADL1NK.apk for an arm64 droid: the native lib (cargo, outside the
# repo), the Java classes, and the app resources. The same toolchain
# deadsh0w's droid uses.
set -eu
repo="$(cd "$(dirname "$0")/.." && pwd)"
. "$repo/android/env.sh"
out="$repo/target/android"
abi=arm64-v8a

# prodjlink is pinned (android/deadsh0w-commit is the one place); the Cargo.toml
# git dependency must name the same commit, or the build refuses to drift.
pin="$(cat "$repo/android/deadsh0w-commit")"
grep -q "rev = \"$pin\"" "$repo/crates/android/Cargo.toml" || {
	echo "crates/android/Cargo.toml does not pin prodjlink to $pin (android/deadsh0w-commit)" >&2
	exit 1
}

sh "$repo/android/cargo.sh" build --release

rm -rf "$out"
mkdir -p "$out/apk/lib/$abi" "$out/apk/assets" "$out/classes"
"$bin/llvm-strip" -o "$out/apk/lib/$abi/libdeadl1nk.so" "$CARGO_TARGET_DIR/aarch64-linux-android/release/libdeadl1nk.so"
if "$bin/llvm-readelf" -d "$out/apk/lib/$abi/libdeadl1nk.so" | grep -q 'libc++_shared'; then
	cp "$bin/../sysroot/usr/lib/aarch64-linux-android/libc++_shared.so" "$out/apk/lib/$abi/"
fi

javac -nowarn --release 8 -cp "$platform" -d "$out/classes" "$repo"/android/java/com/deadguild/deadl1nk/*.java
"$tools/d8" --release --min-api 28 --lib "$platform" --output "$out/apk" "$out"/classes/com/deadguild/deadl1nk/*.class

"$tools/aapt2" compile --dir "$repo/android/res" -o "$out/res.zip"
"$tools/aapt2" link -o "$out/base.apk" -I "$platform" --manifest "$repo/android/AndroidManifest.xml" --min-sdk-version 28 --target-sdk-version 34 --version-code "$(date +%s)" ${DEBUG:+--debug-mode} "$out/res.zip"
(cd "$out/apk" && zip -qr9 "$out/base.apk" assets classes.dex lib)
"$tools/zipalign" -f -p 4 "$out/base.apk" "$out/aligned.apk"

keystore="${KEYSTORE:-$HOME/.android/debug.keystore}"
if [ ! -f "$keystore" ]; then
	mkdir -p "$(dirname "$keystore")"
	keytool -genkeypair -keystore "$keystore" -storepass android -keypass android -alias androiddebugkey -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=Android Debug,O=Android,C=US"
fi
"$tools/apksigner" sign --ks "$keystore" --ks-pass "pass:${KEYSTORE_PASS:-android}" --out "$out/DEADL1NK.apk" "$out/aligned.apk"
ls -l "$out/DEADL1NK.apk"
