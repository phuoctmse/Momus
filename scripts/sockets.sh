#!/bin/sh
set -eu
cd "$(dirname "$0")/../internal/engine/sockets"
object="$(mktemp)"
trap 'rm -f "${object}"' EXIT
for target in amd64:x86_64 arm64:aarch64; do
  name="${target%:*}"
  tools="${target#*:}-linux-gnu"
  "${tools}-as" -o "${object}" "${name}.s"
  "${tools}-objcopy" -O binary -j .text "${object}" "${name}"
done
