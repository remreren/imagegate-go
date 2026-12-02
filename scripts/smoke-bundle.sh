#!/bin/sh
# Runs a bundle from scripts/bundle.sh on the current machine (meant for a clean
# container without image libraries) and checks a few renders.
#   scripts/smoke-bundle.sh dist/imagegate_linux_amd64.tar.gz testdata/bundle
set -eu

tarball=$1
fixtures=$(cd "$2" && pwd)
work=$(mktemp -d)
tar -xzf "$tarball" -C "$work"

cat >"$work/config.yaml" <<EOF
listen: "127.0.0.1:18080"
storages:
  src: {type: fs, root: $fixtures}
  var: {type: fs, root: $work/var}
presets:
  webp: "rs:fit:200:200/f:webp"
  avif: "rs:fit:200:200/f:avif"
  png: "rs:fit:200:200/f:png"
pipelines:
  app: {source: src, destination: var}
EOF

"$work/imagegate/imagegate" -config "$work/config.yaml" >"$work/log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT

i=0
until curl -sf http://127.0.0.1:18080/healthz >/dev/null; do
  i=$((i + 1))
  if [ $i -gt 50 ]; then cat "$work/log"; echo "FAIL: did not start"; exit 1; fi
  sleep 0.2
done

fail=0
check() { # path want_status want_type want_cache
  code_type=$(curl -s -o /dev/null -D "$work/h" -w '%{http_code} %{content_type}' "http://127.0.0.1:18080/app/$1")
  cache=$(tr -d '\r' <"$work/h" | awk -F': ' 'tolower($1)=="x-cache"{print $2}')
  got="$code_type $cache"
  if [ "$got" = "$2 $3 $4" ]; then echo "ok   $1 -> $got"; else echo "FAIL $1 -> $got (want $2 $3 $4)"; fail=1; fi
}
check webp/photo.jpg 200 image/webp MISS
check webp/photo.jpg 200 image/webp HIT
check avif/pic.png 200 image/avif MISS
check png/logo.svg 200 image/png MISS
check webp/missing.jpg 404 "" ""

[ $fail -eq 0 ] || { tail -20 "$work/log"; exit 1; }
echo "all checks passed"
