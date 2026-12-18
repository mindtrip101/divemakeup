# Phase 0 fork baseline

Verified on this branch before the Slice 1A files:

| Item | Value |
|---|---|
| Origin | `https://github.com/mindtrip101/divemakeup` |
| Upstream | `https://github.com/web-casa/divemakeup` |
| Pinned commit | `713a4fc4c6bd06872d952c15bf8f28c57845a3f8` |
| Tag | `v0.5.0` (the commit above is the tag object target) |
| Comparison tag | v0.4.2 is `7a6f88ec8035d98b7499a99085cb859492a788a2`. Do not downgrade to it |
| Module | `github.com/web-casa/divemakeup` |
| Go | 1.27.5, `GOTOOLCHAIN=local` |
| MyGo | `github.com/egoist/mygo v1.0.0-beta.14`, no `replace` |
| MCP Go SDK | `github.com/modelcontextprotocol/go-sdk v1.9.1` |
| purego | `v0.11.1` |
| `golang.org/x/sys` | `v0.50.0` |
| modernc sqlite | `v1.64.0` |

Track upstream on a separate review branch. Do not rewrite imports to a second module path: the gate expressions match `github.com/web-casa/divemakeup`.

```bash
git remote add upstream https://github.com/web-casa/divemakeup.git
git fetch upstream --tags
test "$(git rev-parse 'v0.5.0^{commit}')" = 713a4fc4c6bd06872d952c15bf8f28c57845a3f8
```

The seven Go binaries stay `dive`, `dive-launcher`, `dive-approval`, `dive-broker`, `dive-supervisor`, `dive-runtime`, and `dive-mcp`. `dive-xi2` is a separate read-only C helper, not an eighth Go command. `go.mod` pins are unchanged in Slice 1A because the helper uses system XCB and the Go side does not take a new module.

License and third-party notices from upstream stay in place. Do not commit X authority cookies, broker tickets, ledger snapshots, screenshots, or provider keys.
