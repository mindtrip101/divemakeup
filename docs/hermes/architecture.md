# Hermes Dive Makeup · Architecture and delivery plan

**Decision record for the proposed `mindtrip101/divemakeup` fork.** Reviewed against [upstream v0.5.0](https://github.com/web-casa/divemakeup/tree/713a4fc4c6bd06872d952c15bf8f28c57845a3f8) and [Hermes Agent v1.0.6](https://github.com/NousResearch/hermes-agent/tree/v1.0.6). Host details come from the homelab description. This is a design and test plan. Fork creation, builds and VM tests remain to be run.

**Keep control on VM 115.** Hermes selects a visible control and proposes one bounded action. The interactive XFCE session authenticates the caller, rechecks the target, obtains any human approval and owns the only injector. If the human takes over, a network round trip is never part of stopping input.

| Phase | What becomes usable | Release gate | Implementation brief |
|---|---|---|---|
| 0 | Reproducible upstream build and a private VM 115 test session | Baseline reproduces Linux refusals, with no new listener or data egress | [Baseline below](#phase-0--fork-and-baseline) |
| 1 | Local X11 observation, annotations, semantic targeting and supervised XTest | Real xrdp mouse and keyboard interrupt the agent under load. Ambiguous events disable execution | [Standalone coding brief](phase-1-x11.md) |
| 2 | Hermes skill, opt-in plugin and stdio transport from VM 124 or Spark | Read-only without an execution flag. One authenticated writer after local consent. Link loss revokes | [Bridge, manifest and tests](phase-2-3-integration.md#phase-2--hermes-and-the-tailnet-bridge) |
| 3 | Spark LiteLLM routing and optional push-to-talk | Sensitive data cannot reach a cloud lane, even through retries, tools, auxiliary models or history | [Routing policy and tests](phase-2-3-integration.md#phase-3--model-routing-and-optional-voice) |

## Runtime layout

```text
VM 124 hermes-v1-test (or a separate Spark controller identity)
  Hermes 1.0.6   SKILL.md + status plugin + filtered MCP client
      │ local stdio
  dive-link
      │ OpenSSH over the tailnet only
      ▼
VM 115 hermes-box · Ubuntu 24.04 · dedicated XFCE / xorgxrdp session
  restricted sshd account → dive-attach
      │ private attach socket, fixed peer identity, no X session access
  resident dive-launcher ── dive (local scope, consent, annotation, stop)
      │ verified child, session-bound pipes
  dive-mcp ── view mode → scoped read-only observer
      │ operator mode only, one-shot local ticket + authenticated Unix IPC
  dive-broker / SafetyBroker ── isolated dive-approval
      ├─ X11 observer + read-only AT-SPI + privacy + fresh target checks
      ├─ XI2 monitor → immediate revoke → ledger cleanup
      └─ XTest executor                 dive-supervisor (release only)

Spark · private LiteLLM gateway
  local worker   ← Hermes desktop profile + approved local model requests
  cloud worker   ← separate, policy-approved text planner only
  optional voice ← local transcription / speech aliases, no action authority
```

The diagram shows control ownership. For remote control, only the restricted attach socket crosses Unix users. Keep the existing launcher bootstrap, broker socket, approval and supervisor under one dedicated desktop UID. Never pass X cookies, D-Bus addresses, broker tickets, provider keys or approval nonces through the bridge. The controller may live on Spark without sharing the cloud worker's credentials.

## What the tag actually provides

| Verified source | Consequence for the fork |
|---|---|
| [go.mod](https://github.com/web-casa/divemakeup/blob/v0.5.0/go.mod), [engineering rules](https://github.com/web-casa/divemakeup/blob/v0.5.0/AGENTS.md), [gates](https://github.com/web-casa/divemakeup/blob/v0.5.0/scripts/check_gates.sh) | Preserve module `github.com/web-casa/divemakeup` initially. Gate expressions contain that prefix. Use repo name `mindtrip101/divemakeup` and distribution name `hermes-divemakeup`. Avoid a second Go module or import rewrite during the port. |
| [Observer](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/platform/observe/stub_observe.go), [accessibility](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/platform/observe/ax_other.go), [watcher](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/platform/takeover/stub_watcher.go), [executor](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/executor/stub_executor.go) | Linux selects unsupported factories. Session detection, display transforms and a release tracker already exist. A successful [doctor](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/launcher/diagnostics_v040.go) only detects the display environment on Linux. |
| [Launcher](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/launcher/orchestrator.go#L1044-L1100), [MCP binary](https://github.com/web-casa/divemakeup/blob/v0.5.0/cmd/dive-mcp/main.go), [tool registration](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/mcpserver/server.go#L110-L226) | `--mcp-stdio` starts the execution plane and requires `--accept-execution-consent`. The ticketed child serves stdio. Its eight tools cover status, acquire/release, propose, two task and two VFS operations. There is no desktop inspection tool. Do not persist the consent flag in Hermes. |
| [MCP helpers](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/mcpserver/v040_mcp2.go), [live verifier](https://github.com/web-casa/divemakeup/blob/v0.5.0/cmd/dive-broker/main.go#L280-L350), [broker](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/broker/broker.go#L1028-L1118) | The tag has loopback middleware and a single-use observation guard. Neither proves the stdio proposal referenced a real prior inspection. The verifier gets a fresh snapshot. Add authoritative issuance, binding and consumption at the broker. No HTTP listener is needed. |
| [Takeover](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/broker/broker.go#L624-L691), [dispatch](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/broker/broker.go#L1290-L1414), [peer verification](https://github.com/web-casa/divemakeup/blob/v0.5.0/internal/ipc/peercred_linux.go) | Stop revokes an epoch, cancels, clears challenges and cleans up. Explicitly invalidate the writer and consent too. Extend persistence beyond `Action.Hold` to transient downs. Preserve same-UID broker peer verification. |

## Phase 0 · Fork and baseline

1. On an authorized GitHub workstation check the destination, authenticated owner and any existing fork relationship. If it already exists, verify its parent and preserve its history. If absent, create a GitHub fork under `mindtrip101`. Keep inventory, real deployment configuration, fixtures with private material, logs and evidence outside the public fork. Treat these homelab planning files as private. Publish only sanitized design notes and examples. Preserve [LICENSE](https://github.com/web-casa/divemakeup/blob/v0.5.0/LICENSE), [THIRD_PARTY_NOTICES.md](https://github.com/web-casa/divemakeup/blob/v0.5.0/THIRD_PARTY_NOTICES.md), applicable notices and mark modified files. Review inherited CI and release workflows before enabling publishing.
2. Use a clean checkout. Execute the first command only if the fork is absent and the signed-in user is `mindtrip101`. Stop on access errors or hash mismatches. Track upstream updates on a separate review branch. [GitHub CLI fork reference](https://cli.github.com/manual/gh_repo_fork)

```bash
gh repo fork web-casa/divemakeup --clone=false
git clone https://github.com/mindtrip101/divemakeup.git
cd divemakeup
git remote add upstream https://github.com/web-casa/divemakeup.git
git fetch upstream --tags
test "$(git rev-parse 'v0.5.0^{commit}')" = 713a4fc4c6bd06872d952c15bf8f28c57845a3f8 || exit 1
git switch -c codex/hermes-linux-baseline 713a4fc4c6bd06872d952c15bf8f28c57845a3f8
```

3. Use Go **1.27.5**, `GOTOOLCHAIN=local`, Bash, Git, GNU build tools and a C compiler for race testing. Verify the toolchain and module cache on a trusted build host, then stage source, cached modules and signed checksums over the approved private path. On 115 keep UFW restrictions and use the staged cache or an approved private module proxy. Do not disable checksum verification to get an offline build. Keep MyGo `v1.0.0-beta.14`, MCP Go SDK `v1.9.1`, purego `v0.11.1`, x/sys `v0.50.0` and modernc SQLite `v1.64.0` at the tag's versions. Retain all seven sibling Go binaries and six release targets. [Upstream build policy](https://github.com/web-casa/divemakeup/blob/v0.5.0/AGENTS.md)
4. On VM 115 use a disposable, unprivileged XFCE account with no production credentials, shared clipboard, mapped drives or general administrative rights. Keep existing GTK 4, Vulkan, Mesa and keyring packages. Start from the intended **interactive xrdp session**. Verify a local X socket, session-owned Xauthority, D-Bus and XDG runtime directory. Do not assume `:0` or source an SSH login's display environment. Compare the firewall and listener inventory before and after. Use synthetic apps, no provider keys and no bundled model.

```bash
export GOTOOLCHAIN=local
test "$(go env GOVERSION)" = go1.27.5 || exit 1
go mod verify && ./scripts/check_gates.sh || exit 1
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o bin/ ./cmd/... || exit 1
bin/dive-launcher --version
bin/dive-launcher --doctor --json
DIVEMAKEUP_MCP_SELFCHECK=1 bin/dive-mcp
bin/dive-broker --smoke
bin/dive-launcher --mcp-stdio           # expected refusal without consent
bin/dive-broker --probe --probe-frames 3 # expected nonzero on the untouched Linux tag
```

**Exit tests.** Record the two remotes and immutable SHA, verified checksums, seven binaries, gate results including race and cross-build, redacted session type, extension versions and both negative exit codes. Verify self-check reports the MCP role, the no-consent launch spawns no execution children, and the native probe fails with unsupported capture and an unhealthy watcher. Confirm no extra TCP listener, outbound provider call, input event or changed firewall rule. Doctor, the synthetic benchmark and smoke tests do not establish native support. For comparison, v0.4.2 resolves to `7a6f88ec8035d98b7499a99085cb859492a788a2`. Do not downgrade to bypass a failure.

## Threat model and operating rules

Trust the VM kernel, X server, enrolled desktop user, protected binaries, verified human and local Spark inference zone. Treat page content, accessibility strings, model outputs, remote callers and other tailnet nodes as untrusted. A hostile process already authorized on the same X display can observe or synthesize input and spoof UI. The isolated approval process reduces accidental or model-driven action. It cannot create a secure attention path on X11. Keep hostile workloads and production secrets out of this desktop. Require a separate trusted device or manual action for higher assurance.

| Threat | Required control | Failure behavior |
|---|---|---|
| Prompt injection, spoofed labels, a compromised Hermes controller | Typed targets, action allowlist, no shell or arbitrary D-Bus, server-derived risk, one-use local approvals. Keep payment, credential and elevated prompts manual | Reject, or hand control to the human. Never let tool descriptions grant authority |
| Stale focus, modal, PID/XID reuse, changed geometry | Bind a short-lived observation to process instance, geometry, policy and lease. Recheck target and local patch immediately before dispatch | Burn the observation. Require inspection again. Never retarget silently |
| Competing principals, replay, lost replies | One outstanding action and lease, verified peer generation, deadline, deduplication and status query | Refuse the second writer. Unknown outcomes require reconciliation. Never replay a click |
| Human takeover, monitor hang, session lock or disconnect | Independent XI2 loop, liveness witnesses, local stop latch, epoch cancellation, durable ownership ledger and release-only supervisor | Clear lease, consent, pending actions and overlays. Remain locked on uncertain cleanup |
| Tailnet lateral access or tunnel abuse | Restricted source grants, host pinning, per-controller OpenSSH keys and UIDs, fixed command, no forwarding, private attach socket | Drop connection and revoke. Never expose MCP on a network listener |
| Sensitive pixels, names, audio, inferred text or stored tasks | Classify before reading, again before export. Enforce lane isolation at the gateway, client, context and OS. No raw media through MCP | Block or stay local. No automatic cloud promotion or silent retry |
| Secret leakage through diagnostics or replay | Allow only build IDs, random audit IDs, reason codes, capability bits, counters and timing histograms. Restrict access and retention. Keep crash dumps off | Canary match blocks release. Clear volatile buffers and investigate offline |

**Rollback at any phase.** Trigger local Stop, wait for verified release or isolate the desktop for manual recovery, terminate the bridge and revoke its key/grant. Disable model and voice credentials. Restore the previous verified sibling bundle and configuration together with writes disabled. Preserve unresolved ledger entries. Never auto-resume a task after restart. Store only sanitized evidence privately, keyed to build, VM image, X server, xorgxrdp and policy revision.

**Order of work.** Start the xrdp takeover feasibility test before building the full executor. Observation and annotation can ship locally if that test fails. Remote observation requires its own privacy tests. Enable remote writes only after both the Phase 1 hardware and Phase 2 transport gates pass. Keep the desktop controller offline or mock-driven until the Phase 3 local gateway passes its isolation tests.
