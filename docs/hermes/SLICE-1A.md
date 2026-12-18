# Slice 1A — read-only X11/XI2 takeover detection

Slice 1A watches a local Xorg display and fails closed when the human, the helper, or the attachment is uncertain. Capture, overlay, AT-SPI actions, and XTest injection are not in this slice. `executor` on Linux returns `ErrExecutionDisabled` for `Execute`, `ReleaseKey`, and `ReleaseButton`.

## What is in the branch

| Path | Role |
|---|---|
| `native/linux/dive-xi2/` | C11 helper. XI ≥ 2.2 raw key, button, motion, touch, and hierarchy. No XTest linkage |
| `internal/platform/xi2wire` | 96-byte frames. No key text |
| `internal/platform/inputecho` | One pending echo. Match needs source, edge, detail, generation, and deadline. A deadline alone never matches |
| `internal/platform/session` | Local `:N` binding, logind lock hint, display-socket witness, xrdp connected-peer witness |
| `internal/platform/takeover/runner_linux.go` | Helper lifecycle, ingress stop latch, 300 ms stale cutoff |
| `internal/platform/observe/backend_linux.go` | Capture factory present and fail-closed |
| `internal/executor/executor_linux.go` | Injection compiled off |
| `qa/linux/run-xvfb.sh` | Headless tests. Not a human-takeover certificate |
| `qa/linux/run-xrdp.sh` | Attended VM 115 commands |

xorgxrdp replays Caps Lock, Num Lock, and Scroll Lock. Those events are `ClassLockReplay` only when the helper sets the lock-key flag and the source is a calibrated XTEST keyboard, or an extra source the operator recorded. The same lock key on the xrdp slave keyboard is human takeover. A pending echo for a different key is not consumed by that replay, including when the replay arrives inside the 75 ms echo budget.

An uncalibrated XTEST event latches the matcher unhealthy. No production path treats an uncalibrated runtime as ready to type.

## Headless check

```bash
export GOTOOLCHAIN=local
./qa/linux/run-xvfb.sh
```

## VM 115 attended check

Run these inside the disposable XFCE xrdp session, with the operator at the RDP client. Do not source `DISPLAY` from an SSH login. Do not point this at a production account.

```bash
export GOTOOLCHAIN=local
# Session display, for example :10 or :11. Confirm it is local.
printf 'DISPLAY=%s\n' "$DISPLAY"
test -S "/tmp/.X11-unix/X${DISPLAY#:}"
./native/linux/dive-xi2/build.sh
./qa/linux/run-xrdp.sh --i-am-present
```

During the 20 second census, move the RDP pointer, click, scroll, type one non-secret key, and press Escape. Then disconnect the RDP client while Xorg is still up and run the monitor probe again. The second probe must exit non-zero with `xrdp_listener_only` or `xrdp_witness_absent` once the client is gone.

`run-xrdp.sh` prints device ids, names, and class counts. It does not print keycodes. `execution_permitted` in the JSON is false. `capabilities.inject` and `capabilities.capture` are false.

The profile is `docs/hermes/examples/companion-profile.json`. It sets `require_xrdp_witness` and rejects unattended consent. A file that sets `allow_inject` or `allow_capture` is rejected.

Build the helper on the target architecture. Do not copy a host `dive-xi2` into a cross-build. Packages: `build-essential pkg-config libxcb1-dev libxcb-xinput-dev libxcb-xkb-dev libxkbcommon-dev libxkbcommon-x11-dev`. Runtime: `libxcb1 libxcb-xinput0 libxcb-xkb1 libxkbcommon0 libxkbcommon-x11-0`.

## Still locked

XTest injection, AT-SPI `DoAction`, overlay, broker desktop inspect/propose, Hermes `dive-link` / `dive-attach`, and LiteLLM routing are not implemented. Xvfb passing does not close acceptance rows X07 or X09. Those stay for the operator on VM 115.
