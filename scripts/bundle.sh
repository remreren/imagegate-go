#!/bin/bash
# Builds imagegate inside ghcr.io/imgproxy/imgproxy-base and bundles it with the
# libvips stack it links against, so it runs on a plain glibc Linux:
#   dist/imagegate/{imagegate, lib/*.so*}  +  dist/imagegate_linux_amd64.tar.gz
# The binary finds lib/ via RUNPATH=$ORIGIN/lib, the libs find each other via $ORIGIN.
set -euo pipefail

out=dist/imagegate
rm -rf dist && mkdir -p "$out/lib"

export CGO_ENABLED=1
export CGO_LDFLAGS='-Wl,-rpath,$ORIGIN/lib'
go build -trimpath -ldflags "-s -w -X main.version=${VERSION:-dev}" -o "$out/imagegate" .

# Every library resolved from imgproxy-base's prefix gets copied next to the binary.
LD_LIBRARY_PATH=/opt/imgproxy/lib ldd "$out/imagegate" \
  | awk '$3 ~ "^/opt/imgproxy/lib/" {print $3}' \
  | while read -r f; do cp -L "$f" "$out/lib/"; done

# imgproxy-base builds them with RUNPATH=/opt/imgproxy/lib; point them at their own folder.
for f in "$out"/lib/*.so*; do patchelf --set-rpath '$ORIGIN' "$f"; done

# Nothing may resolve outside lib/ except the base system libraries.
missing=$(env -u LD_LIBRARY_PATH ldd "$out/imagegate" | grep -E 'not found|/opt/imgproxy' || true)
if [ -n "$missing" ]; then
  echo "unbundled libraries:" >&2
  echo "$missing" >&2
  exit 1
fi

tar -C dist -czf dist/imagegate_linux_amd64.tar.gz imagegate
