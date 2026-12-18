#!/usr/bin/env bash
# Headless Slice 1A checks. Xvfb does not certify a human at the xrdp client.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
export GOTOOLCHAIN=local
if ! command -v Xvfb >/dev/null 2>&1; then
  echo "FAIL: Xvfb is not installed" >&2
  exit 1
fi
./native/linux/dive-xi2/build.sh
exec go test -count=1 -timeout 180s \
  ./internal/platform/inputecho/ \
  ./internal/platform/session/ \
  ./internal/platform/xi2wire/ \
  ./internal/platform/takeover/ \
  ./internal/platform/observe/ \
  ./internal/executor/ \
  ./internal/ports/
