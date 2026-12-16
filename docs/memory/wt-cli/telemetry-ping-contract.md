---
type: memory
description: "`wt` usage telemetry, including local use recording and the background `shll telemetry flush` upload, eligibility and opt-out, invocation filtering, exit-hook wiring and signal exits, toolkit-owned state, the no-network-code guard, and loopback test coverage."
---
# wt-cli: Telemetry Ping Contract

**Domain**: wt-cli

## Overview

`wt` reports anonymous usage through the shared HexoKit telemetry library, `github.com/sahil87/shll/src/telemetry` v0.2.0. `wt` makes no network request: the library records the use in a local file and starts `shll telemetry flush` in the background, which sends the ping. The shared module owns recording, eligibility, the notice, and telemetry state.

## Requirements

### Requirement: Local recording and background upload

For an eligible invocation, `telemetry.Start` records the use in `$XDG_STATE_HOME/shll/telemetry/wt.json` (default `~/.local/state/shll/telemetry/wt.json`) as the UTC day, the `wt` version, and the install channel. It then starts `shll telemetry flush` as a detached background process in its own session, with the null device as its input and output. That process sends the ping. The library starts the uploader at most once per day for `wt`, and again only after 15 minutes while a use is unsent. A running HexoKit daemon also sends recorded uses.

`shll` is optional. The library looks it up on `PATH`. On a machine without `shll` (and without a running HexoKit daemon), or with a `shll` too old to know `telemetry flush`, the use is recorded and never sent. A use that is not sent on its own UTC day is dropped. `wt` does not wait for the uploader, read its output, or change behavior by whether it started.

The `wt` binary links no network code. `TestBinary_LinksNoNetworkCode` runs `go list -deps ./cmd/wt` and fails when the list contains `net/http` or `crypto/tls`. Test files import `net/http` for the loopback collector, and `go list -deps` on the command package leaves them out.

### Requirement: Release eligibility and opt-out

The library records at most one `wt` use per UTC day. It suppresses recording and sending for development builds, in CI, with `DO_NOT_TRACK=1`, after `shll telemetry disable`, and until 24 hours after the one-time notice. Each rule applies when `wt` records and again when the uploader sends. The notice appears on terminal stderr. Telemetry leaves stdout and command exit codes untouched, including when a use cannot be recorded or sent.

Constitution v1.3.0, Principle I permits the library to keep the install ID and opt-out in `$HOME/.config/shll/telemetry.json` and per-tool use records and the notice record in `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`). The toolkit owns these files. The same carve-out permits starting `shll telemetry flush` in the background and states that `shll` is not a runtime dependency. Worktree commands derive their behavior independently of telemetry state, and the exception is limited to telemetry.

### Requirement: Invocation filtering

The library's housekeeping filter (`telemetry.Housekeeping`) skips `shell-init`, `completion`, `__complete`, `help-dump`, `help`, `version`, `update`, `skill`, a leading `-v`, and help or version flags (`--help`, `-h`, `--version`). `wt` applies `notUse` before calling the library. The check reads `os.Args[1:]` and has two rules of its own:

1. It skips an invocation when the first argument is `open` and the literal arguments `--list` and `--json` both occur before `--`, in either order.
2. It skips an invocation when the first argument is `serve` (hidden internal NDJSON stdio worker plumbing, spawned by HexoKit including to query `open --list --json`).

The registry check matches argument tokens without interpreting Cobra's boolean values. `wt open --list=true --json` is eligible, while `wt open --list --json --json=false` is skipped. The plain `wt open --list` table, bare `wt`, and delegated calls such as `wt create`, `wt delete`, `wt open <path>`, and `wt list --json` are eligible, subject to the library's rules. See the [skill command](/wt-cli/skill-command-contract.md), [app registry](/wt-cli/open-list-contract.md), and [serve stdio contract](/wt-cli/serve-stdio-contract.md).

### Requirement: Exit hook on command exit

In `src/cmd/wt/main.go`, `main` exits with the code from `withPing(version, os.Args[1:], execute)`. For eligible arguments, `withPing` calls `telemetry.Start` with tool name `wt` and the binary's stamped version before the command runs. It registers `ping.Wait` with `wt.BeforeExit` before invoking `execute` and calls `ping.Wait` before returning the command's exit code. A wait on a nil run is a no-op. In a real run `Wait` returns at once, because the upload runs in another process. Under `telemetrytest.Isolate` the upload runs inside the test's own process and `Wait` gives it up to 300 ms.

Subcommands return `*wt.ExitCodeError` from `RunE` and `execute` maps them via `mapRootError`, returning the typed exit code through `withPing` so `ping.Wait` runs normally before `main` exits. `wt.BeforeExit`, `wt.Exit`, and `wt.ExitWithError` remain exported in `src/internal/worktree/errors.go` to honor the exit-hook contract if any caller uses direct exit. When the SIGINT/SIGTERM rollback handler in `create` or `delete` takes the process exit, it calls `wt.ExitNow(130)` after cleanup and skips the hook.

### Requirement: Isolated tests and exit guard

`src/cmd/wt/telemetry_test.go` drives `withPing` with a local `httptest` collector, a temporary home via `telemetrytest.Isolate`, and a fixed clock via `telemetrytest.SetNow` for the daily limit tests. Under `Isolate` the upload runs in the test process, so the collector receives the ping without a `shll` binary on `PATH` and no background process starts. The tests cover daily deduplication, command exit codes, opt-out, development versions, and invocation filtering, including `skill`, `-v`, `open --list --json`, and `serve --stdio`. `TestNotUse_AppRegistryAndServe` checks that `notUse` matches the app registry and `serve`, and that `telemetry.Housekeeping` covers `skill` and `-v`. A child test process exercises `wt.ExitWithError` and verifies delivery and the exit code. The child requires a loopback collector IP before enabling the upload. The collector counts requests and checks the tool and version fields.

`TestExit_NoBareOsExit` checks non-test Go files under `src/` for direct `os.Exit` references and allows them in `cmd/wt/main.go` and `internal/worktree/errors.go`. `TestExit_NoDirectSubcommandExit` checks non-test Go files under `src/cmd/wt/` and forbids `wt.Exit` and `wt.ExitWithError` so subcommands stay safe inside `wt serve --stdio`. `TestExit_BeforeExitHook` uses child processes to verify that `Exit` runs the registered hook and `ExitNow` bypasses it, with both preserving the supplied code.

## Design Decisions

### Reuse the toolkit library

**Decision**: Keep `withPing` in `cmd/wt` as process wiring and delegate telemetry policy and I/O to the shared Go module.

**Why**: A single library applies the same opt-out, notice, and daily limit across toolkit tools.

**Rejected**: A local implementation would duplicate those guarantees and could diverge from toolkit policy.

*Introduced by*: `261206-ue1i-telemetry-ping`

### Run the exit hook at the process exit boundary

**Decision**: Call `Wait` when the command returns or takes a `wt.Exit` path. Keep signal-driven rollback exits immediate after cleanup.

**Why**: Direct process exits bypass deferred functions. A hook in a signal-handler goroutine would let the command goroutine continue mutating worktrees after the interrupt.

**Rejected**: A deferred call in `main` misses direct exits. Running the hook on signal-handler exits delays process shutdown while command work can continue.

*Introduced by*: `261206-ue1i-telemetry-ping`

### Upload from another process

**Decision**: `wt` records the use and leaves the upload to `shll telemetry flush`, started in the background. The `wt` binary links no HTTP client or TLS stack.

**Why**: An in-process upload adds about 6 MB of network code to a binary that needs none of it for worktree work (about 14.1 MB with it and 8.0 MB without, linux/amd64, `CGO_ENABLED=0`), and holds the exit while a request is in flight.

**Rejected**: Posting the ping from `wt` keeps counting machines without `shll`, at the cost of the binary size and the exit wait.
