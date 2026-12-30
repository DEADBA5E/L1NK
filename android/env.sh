# Sourced by the android build scripts: the toolchain paths for an arm64 build.
# The same toolchain deadsh0w's droid uses (SDK/NDK under
# /opt/homebrew/share/android-commandlinetools, openjdk 17, cargo for the
# aarch64-linux-android target).
sdk="${ANDROID_HOME:-/opt/homebrew/share/android-commandlinetools}"
ndk="${ANDROID_NDK_HOME:-$sdk/ndk/27.2.12479018}"
tools="$sdk/build-tools/34.0.0"
platform="$sdk/platforms/android-35/android.jar"
bin="$(ls -d "$ndk"/toolchains/llvm/prebuilt/*/bin)"
clang="$bin/aarch64-linux-android28-clang"
export ANDROID_HOME="$sdk"
# cargo here is rustup's (with the android target), not Homebrew's rust.
export PATH="$HOME/.cargo/bin:/opt/homebrew/opt/openjdk@17/bin:$PATH"
export CC_aarch64_linux_android="$clang" CXX_aarch64_linux_android="$clang++" AR_aarch64_linux_android="$bin/llvm-ar"
export CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER="$clang"
export CARGO_TARGET_DIR="$repo/target/android-cargo"
