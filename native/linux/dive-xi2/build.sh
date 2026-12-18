#!/usr/bin/env bash
# Build the read-only dive-xi2 helper. Refuses an XTest-linked binary.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

if ! pkg-config --exists xcb xcb-xinput xcb-xkb xkbcommon xkbcommon-x11; then
  echo "FAIL: dive-xi2 needs build-essential pkg-config libxcb1-dev libxcb-xinput-dev libxcb-xkb-dev libxkbcommon-dev libxkbcommon-x11-dev" >&2
  exit 1
fi
if grep -E 'xcb/xtest|XTestFake|libXtst|-lXtst' main.c >/dev/null; then
  echo "FAIL: dive-xi2 source references XTest" >&2
  exit 1
fi

cc -std=c11 -O2 -Wall -Wextra -Werror \
  -o dive-xi2 main.c \
  $(pkg-config --cflags --libs xcb xcb-xinput xcb-xkb xkbcommon xkbcommon-x11)

if nm -a dive-xi2 | grep -Ei 'xtest|XTest|xcb_test_' >/tmp/dive-xi2-nm.txt; then
  echo "FAIL: dive-xi2 linked XTest symbols" >&2
  cat /tmp/dive-xi2-nm.txt >&2
  exit 1
fi
echo "built $(pwd)/dive-xi2 (read-only, no XTest)"
