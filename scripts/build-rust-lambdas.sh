#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../functions"
# The existing Rust functions still run on provided.al2. Zig pins the linked
# glibc version to 2.26, including when Ubuntu has a newer host glibc.
for function in collectandstorenearearthobjects readpeople retrievenearearthobjects getpeopleinspacedata readupcominglaunches; do
  cargo lambda build --manifest-path "$function/Cargo.toml" --release --locked \
    --target aarch64-unknown-linux-gnu.2.26 --lambda-dir "$PWD/out"
done

for binary in readnearearthobjects readpeople retrievenearearthobjects getpeopleinspacedata readupcominglaunches; do
  bootstrap="out/$binary/bootstrap"
  test -x "$bootstrap"
  if command -v readelf >/dev/null; then
    readelf --file-header "$bootstrap" | grep -q 'Machine:.*AArch64'
    versions=$(readelf --version-info --wide "$bootstrap")
    newest=$(grep -Eo 'GLIBC_[0-9]+(\.[0-9]+)+' <<<"$versions" | sed 's/^GLIBC_//' | sort -V | tail -1)
    if [[ $(printf '%s\n' "$newest" 2.26 | sort -V | tail -1) != 2.26 ]]; then
      printf '%s requires glibc %s, above the Amazon Linux 2 limit.\n' "$bootstrap" "$newest" >&2
      exit 1
    fi
  fi
done
