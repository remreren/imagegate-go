#!/bin/sh
set -e

if [ ! -f "$IMAGEGATE_CONFIG" ]; then
  echo "imagegate: config not found at $IMAGEGATE_CONFIG (mount one or set IMAGEGATE_CONFIG)" >&2
  exit 1
fi

exec imagegate serve "$@"
