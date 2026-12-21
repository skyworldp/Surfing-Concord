#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
build=${BUILD_DIR:-$root/build}
out=${OUT_DIR:-$root/dist}
source "$root/ci/android-env.sh"
mkdir -p "$out"
cd "$root/bridge"
go mod verify
go test -mod=readonly -count=1 ./...
go vet -mod=readonly ./...
CGO_ENABLED=1 GOOS=android GOARCH="$goarch" CC="$clang" CXX="$clang++" \
  go build -mod=readonly -buildmode=pie -trimpath -buildvcs=false \
    -ldflags='-s -w -buildid= -linkmode=external -extldflags=-Wl,-z,max-page-size=16384' \
    -o "$out/scctl" .
bash "$root/ci/check-elf.sh" "$out/scctl" | tee "$out/bridge-elf.txt"
