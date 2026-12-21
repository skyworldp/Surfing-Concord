#!/usr/bin/env bash
# Source after selecting the target. Do not set host CC or GOOS for cargo's build scripts.
set -euo pipefail
target=${TARGET:-aarch64-linux-android}
case "$target" in
  aarch64-linux-android) abi=arm64-v8a; goarch=arm64; machine=AArch64 ;;
  x86_64-linux-android) abi=x86_64; goarch=amd64; machine='Advanced Micro Devices X86-64' ;;
  *) echo "Unsupported Android target $target" >&2; exit 2 ;;
esac
ndk=${ANDROID_NDK_HOME:?set ANDROID_NDK_HOME to Android NDK r28c}
grep -q 'Pkg.Revision = 28.2.13676358' "$ndk/source.properties"
export ANDROID_NDK_ROOT=$ndk ANDROID_NDK_HOME=$ndk
host=$ndk/toolchains/llvm/prebuilt/linux-x86_64
clang=$host/bin/${target}29-clang
under=${target//-/_}
upper=${under^^}
mkdir -p "$build"
toolchain=$build/$target.cmake
printf 'set(ANDROID_ABI "%s")\nset(ANDROID_PLATFORM "android-29")\ninclude("%s/build/cmake/android.toolchain.cmake")\n' "$abi" "$ndk" > "$toolchain"
export "CC_$under=$clang" "CXX_$under=$clang++" "AR_$under=$host/bin/llvm-ar"
export "CARGO_TARGET_${upper}_LINKER=$clang" "CMAKE_TOOLCHAIN_FILE_$under=$toolchain"
export "BINDGEN_EXTRA_CLANG_ARGS_$under=--sysroot=$host/sysroot --target=${target}29"
export BORING_BSSL_RUST_CPPLIB=c++_static
# rustc drives the C linker with -nodefaultlibs. Complete the NDK static C++ runtime.
export "CARGO_TARGET_${upper}_RUSTFLAGS=-C link-arg=-lc++abi -C link-arg=-lunwind -C link-arg=-Wl,-z,max-page-size=16384"
export CONCORD_TSNET_REQUIRED=1 CONCORD_ANDROID_ROOT=1 GOTOOLCHAIN=local
export CARGO_PROFILE_RELEASE_LTO=thin CARGO_PROFILE_RELEASE_CODEGEN_UNITS=8
export CARGO_BUILD_JOBS=${CARGO_BUILD_JOBS:-3} GOMAXPROCS=${GOMAXPROCS:-3}
unset CONCORD_TSNET_SHA256 CONCORD_TSNET_LIB
