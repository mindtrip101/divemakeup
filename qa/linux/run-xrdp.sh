#!/usr/bin/env bash
# Attended VM 115 check. Run inside the disposable XFCE xrdp session.
# This script never injects input and never enables execution.
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
export GOTOOLCHAIN=local

if [[ "${1:-}" != "--i-am-present" ]]; then
  echo "Refusing to run without an operator at the xrdp client." >&2
  echo "From the XFCE session (not an SSH login), run:" >&2
  echo "  ./qa/linux/run-xrdp.sh --i-am-present" >&2
  exit 2
fi
if [[ -z "${DISPLAY:-}" || "${DISPLAY}" != :* ]]; then
  echo "FAIL: DISPLAY must be the local xrdp display (:N), not a forwarded display" >&2
  exit 2
fi
if [[ -n "${WAYLAND_DISPLAY:-}" ]]; then
  echo "FAIL: WAYLAND_DISPLAY is set; this slice is the X11 profile" >&2
  exit 2
fi

./native/linux/dive-xi2/build.sh
HELPER="${ROOT_DIR}/native/linux/dive-xi2/dive-xi2"
PROFILE="${ROOT_DIR}/docs/hermes/examples/companion-profile.json"

echo "=== read-only device census (no keycodes) ==="
go run ./qa/linux/xi2calibrate --helper "$HELPER" --seconds 20

echo "=== monitor probe (injection must stay false) ==="
go build -o "${ROOT_DIR}/bin/dive-broker" ./cmd/dive-broker
"${ROOT_DIR}/bin/dive-broker" --probe-monitor=true --smoke=false \
  --companion-profile "$PROFILE" \
  --xi2-helper "$HELPER"
echo "Execution remains compiled off. Do not treat this as an XTest grant."
