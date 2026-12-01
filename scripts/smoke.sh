#!/usr/bin/env bash
# End-to-end check against the Compose stack. Needs: docker, curl (>= 7.75), vips CLI.
set -euo pipefail
cd "$(dirname "$0")/.."

GW=http://localhost:8080
S3=http://localhost:8333
s3() { curl -sS --aws-sigv4 "aws:amz:eu-central-1:s3" --user any:any "$@"; }
fails=0
check() { # name expected actual
  if [[ "$2" == "$3" ]]; then echo "PASS $1"; else echo "FAIL $1: want '$2', got '$3'"; fails=$((fails + 1)); fi
}
hdr() { # header-name curl-args...
  local name=$1; shift
  curl -sS -o /dev/null -D - "$@" | tr -d '\r' | awk -v h="$(tr '[:upper:]' '[:lower:]' <<<"$name")" -F': ' 'tolower($1)==h {print $2}'
}
code() { curl -sS -o /dev/null -w '%{http_code}' --path-as-is "$@"; }

rm -rf data/x-variants data/y-variants data/y-originals
mkdir -p data/x-variants data/y-variants data/y-originals
chmod 777 data/x-variants data/y-variants
docker compose up -d --build

for _ in $(seq 1 120); do curl -sf "$GW/healthz" >/dev/null && curl -s -o /dev/null "$S3" && break; sleep 1; done

tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
vips xyz "$tmp/image1.png" 800 600
s3 -X PUT "$S3/bucket1" -o /dev/null
s3 -X PUT "$S3/variants" -o /dev/null
s3 -T "$tmp/image1.png" "$S3/bucket1/image1.png" -o /dev/null
cp "$tmp/image1.png" data/y-originals/image1.png

# xapp: S3 source -> fs destination, host form
check "xapp 1st MISS" MISS "$(hdr X-Cache -H 'Host: storage.xapp.com' "$GW/large/image1.png")"
check "xapp 2nd HIT" HIT "$(hdr X-Cache -H 'Host: storage.xapp.com' "$GW/large/image1.png")"
check "xapp variant on disk" yes "$([[ -f data/x-variants/large/image1.png ]] && echo yes || echo no)"

# yapp: fs source -> S3 destination, path form
check "yapp 1st MISS" MISS "$(hdr X-Cache "$GW/yapp/small/image1.png")"
check "yapp 2nd HIT" HIT "$(hdr X-Cache "$GW/yapp/small/image1.png")"
check "yapp variant in S3" 200 "$(s3 -o /dev/null -w '%{http_code}' -I "$S3/variants/yapp/small/image1.png")"

check "small is webp" image/webp "$(hdr Content-Type "$GW/xapp/small/image1.png")"
check "ypreview BYPASS" BYPASS "$(hdr X-Cache "$GW/ypreview/small/image1.png")"
check "unknown pipeline" 404 "$(code "$GW/nope/large/x.png")"
check "missing original" 404 "$(code "$GW/xapp/large/missing.png")"
check "traversal" 400 "$(code "$GW/xapp/large/..%2fx")"

echo "failures: $fails"
exit "$fails"
