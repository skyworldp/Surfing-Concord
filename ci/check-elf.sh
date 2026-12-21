#!/usr/bin/env bash
set -euo pipefail
build=${BUILD_DIR:-$(dirname "$1")/../build}
source "$(dirname "$0")/android-env.sh"
for binary in "$@"; do
  file "$binary"
  report=$("$host/bin/llvm-readelf" -h -l -d -V -n "$binary")
  printf '%s\n' "$report" | grep -E 'Class:|Type:|Machine:|LOAD |interpreter|NEEDED|FLAGS_1|Android|Name: LIBC'
  grep -Eq 'Class: *ELF64' <<<"$report"
  grep -Eq 'Type: *DYN' <<<"$report"
  grep -Fq "$machine" <<<"$report"
  if grep -Eq 'GLIBC_|libc\.so\.6|ld-linux|musl|libc\+\+_shared' <<<"$report"; then
    echo "Unexpected runtime dependency" >&2; exit 1
  fi
  if [[ "$binary" != *.so ]]; then
    grep -Fq '/system/bin/linker64' <<<"$report"
  fi
  while read -r align; do (( align >= 16384 )) || { echo "Not 16K-aligned" >&2; exit 1; }; done < <(awk '$1=="LOAD"{print $NF}' <<<"$report")
done
