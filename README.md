<h1 align='center'>
Gandhi Gravity
</h1>

Build, verify and research with any AI agents.

## Description

- The design system of the app is declared in `specs/gandhi_gravity_design_system.md`
- The Functional Specification Document is specified in `specs/gandhi_gravity_fsd.md`
- The Product Requirements Document is specified in `specs/gandhi_gravity_prd.md`
- The menus, layouts and components are specified in `specs/gandhi_gravity_stitch_ui_components.md`
- Implementation notes and slice history live in `docs/IMPLEMENTATION.md`
- Current development status per spec item lives in `STATUS.md`

## Development Setup

### Prerequisites

| Tool | Required? | Why / How |
| :--- | :--- | :--- |
| **Go 1.26 or newer** (tested with Go 1.27.5) | Required | All current code is Go (`go.work` declares `go 1.26.0`). Install from <https://go.dev/dl/> or your package manager and make sure `go version` works in your shell. |
| **Git** | Required | The checkpoint engine shells out to `git` (private shadow repository), so `gg -p`, `gg checkpoints`, and the checkpoint tests need `git` on `PATH`. Verify with `git --version`. |
| **Network access on first run** (or pre-populated `GOMODCACHE`) | Required once | Go downloads module dependencies listed in each package's `go.sum` from `GOPROXY`. |
| **C compiler** (`gcc`, or `clang` from Xcode CLT on macOS) | Optional | Only for `-race` tests (`CGO_ENABLED=1`). Normal build/test does not need cgo. |
| **`buf` CLI** + `protoc-gen-go` + `protoc-gen-connect-go` | Optional | Only if you edit `.proto` files. Generated Go/Connect bindings under `packages/proto/gen/` are committed, so regenerating is not needed to build or test. |
| **OS sandbox backend** | Optional | Live sandbox tests skip when unavailable. Windows needs Windows 11 24H2 (build 26100+) for AppContainer; macOS uses built-in `sandbox-exec`; Linux needs `bwrap` (bubblewrap, e.g. `apt install bubblewrap`). |
| **Node.js / TypeScript toolchain** | Not needed yet | The TypeScript UI/desktop/web-remote packages do not exist yet. This section will be updated when they are scaffolded. |

### Quick Start

```sh
git clone <repository-url>
cd gandhi-gravity
go version   # must be >= go1.26
git --version
```

The repository root is a Go workspace (`go.work`), not a Go module, so always address modules explicitly from the repo root:

```sh
# Build and static-check everything
go build ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...
go vet   ./packages/proto/... ./packages/vault/... ./packages/cli/... ./packages/daemon/...
gofmt -l packages          # must print nothing

# Run the full test suite (headless, no external network, no credentials needed)
go test -count=1 ./packages/vault/... ./packages/cli/... ./packages/daemon/...

# Build the CLI into a temp directory (do not leave a gg binary in the repo root)
go build -o /tmp/gg ./packages/cli/cmd/gg
```

Do **not** use `go build ./packages/...` or `go test ./packages/...` — that fails because the root is a workspace and not a module. Name each module path as shown above.

### Tests, Secrets & Local State

- Unit/integration tests are fully headless and hermetic: they use temporary `HOME`/`USERPROFILE` directories, fake providers (`httptest`), a fake keyring, and test passphrases. No real API keys, accounts, network access, or system keyring entries are required.
- Running the real CLI manually uses `~/.gandhi-gravity/` (vault, SQLite store, `models.json`, checkpoints, `cli/settings.json`). For headless vault unlocking set `GG_VAULT_PASSPHRASE_FILE` to a `0600` file containing your passphrase; otherwise the OS keyring is used.
- `TestStartStopRestartWithBinary` in `packages/cli/internal/servercmd` invokes `go build` via `PATH`, so `go` must be on `PATH` when running that package's tests.

### Optional: Race Tests

Requires a C compiler on `PATH`:

```sh
CGO_ENABLED=1 go test -race ./packages/vault/... ./packages/cli/... ./packages/daemon/...
```

### Optional: Proto Regeneration

Only when changing `packages/proto/**/*.proto`:

```sh
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.21.1
# Install buf (a release supporting buf.yaml v2), e.g.:
go install github.com/bufbuild/buf/cmd/buf@latest
# Ensure $(go env GOPATH)/bin is on PATH, then from packages/proto:
cd packages/proto
buf lint && buf generate
```

Proto files must live at `packages/proto/<proto package path>/...` (e.g. `product/v1/conversation.proto`).

## Specifications & Status

- `AGENTS.md` — engineering rules, invariants, verification gates and required slice workflow for all contributors/agents.
- `STATUS.md` — Done / On it / To do status matrix for every requirement, command, tool and UI component.
- `docs/IMPLEMENTATION.md` — detailed per-slice decisions, contracts, tests, deferred items and `shortcut:` notes.
