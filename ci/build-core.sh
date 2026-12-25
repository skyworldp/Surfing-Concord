#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
src=${CONCORD_SRC:-$root/concord}
build=${BUILD_DIR:-$root/build}
out=${OUT_DIR:-$root/dist}
source "$root/ci/android-env.sh"
mkdir -p "$out"
cd "$src"
if [[ ${SC_DEVELOPMENT:-0} != 1 ]]; then
  test "$(git rev-parse HEAD)" = 7305c410cbba7d09e75aef7f9e74c8cf85f375c3
  git diff --exit-code --quiet
  git apply --check "$root"/patches/concord/*.patch
  git apply "$root"/patches/concord/*.patch
fi
python3 "$root/ci/check-android-tun.py" "$src"
sha=a41b5d356aea97a529fe27e0f7316d2f9d946d75927476cf9cf1b90637d00505
if ! echo "$sha  assets/ca-certificates.crt" | sha256sum -c - --status; then
  curl --fail --location --retry 4 -o assets/ca-certificates.crt https://curl.se/ca/cacert-2026-09-25.pem
fi
echo "$sha  assets/ca-certificates.crt" | sha256sum -c -
{
  rustc -Vv
  go version
  "$clang" --version
  echo "target=$target api=29 abi=$abi"
  echo 'CONCORD_TSNET_REQUIRED=1 CONCORD_ANDROID_ROOT=1'
  grep -E '^toolchain|tailscale v' crates/tsnet/go/go.mod
} | tee "$out/toolchain.txt"
export CARGO_TARGET_DIR=${CARGO_TARGET_DIR:-$build/target}
cargo build --locked --release -p concord-desktop --bin concord --target "$target" \
  --message-format=json-render-diagnostics 2> >(tee "$out/cargo.log" >&2) > "$build/cargo-$target.jsonl"
python3 "$root/ci/collect.py" "$build/cargo-$target.jsonl" "$out"
bash "$root/ci/check-elf.sh" "$out/concord" "$out/libconcord_tsnet.so" | tee "$out/elf.txt"
