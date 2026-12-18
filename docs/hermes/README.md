# Hermes Dive Makeup design notes

These notes are the Phase 0 design record for the `mindtrip101/divemakeup` fork of upstream `web-casa/divemakeup` v0.5.0 (`713a4fc4c6bd06872d952c15bf8f28c57845a3f8`). The Go module path stays `github.com/web-casa/divemakeup`.

Homelab inventory, deployment configuration, credentials, X authority files, logs, and raw session evidence stay out of this tree.

| Document | Role |
|---|---|
| [architecture.md](architecture.md) | Threat model, runtime layout, Phase 0 fork rules |
| [phase-1-x11.md](phase-1-x11.md) | Linux X11 slices. This branch implements **Slice 1A only** |
| [phase-2-3-integration.md](phase-2-3-integration.md) | Hermes bridge and model-routing boundaries. Not implemented |
| [BASELINE.md](BASELINE.md) | Fork hygiene and the upstream pin |
| [SLICE-1A.md](SLICE-1A.md) | What landed, what stays off, and the VM 115 commands |
