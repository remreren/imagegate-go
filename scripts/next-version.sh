#!/bin/sh
# Prints the next release tag.
#   scripts/next-version.sh            from commits since the last tag (svu):
#                                      feat: -> minor, fix:/other -> patch, "!"/BREAKING CHANGE -> major
#   scripts/next-version.sh v1.2.0-rc1 a custom version, used as-is after validation
set -eu

SVU="${SVU:-go run github.com/caarlos0/svu/v3@v3.4.4}"

if [ $# -gt 0 ] && [ -n "$1" ]; then
  v=$1
  if ! printf '%s' "$v" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
    echo "invalid version '$v' (want vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-pre)" >&2
    exit 1
  fi
else
  if [ -z "$(git tag -l 'v*')" ]; then
    v=v0.1.0
  else
    v=$($SVU next --always)
  fi
fi

if git rev-parse -q --verify "refs/tags/$v" >/dev/null; then
  echo "tag $v already exists" >&2
  exit 1
fi
echo "$v"
