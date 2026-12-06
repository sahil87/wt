---
type: memory
description: "`wt` usage telemetry, including sender eligibility and opt-out, invocation filtering, bounded waits and signal exits, toolkit-owned state, and loopback test coverage."
---
# wt-cli: Telemetry Ping Contract

**Domain**: wt-cli

## Overview

`wt` reports anonymous usage through the shared HexoKit sender, `github.com/sahil87/shll/src/telemetry` v0.1.0. The shared module owns sending, eligibility, the notice, and telemetry state.

## Requirements

### Requirement: Release eligibility and opt-out

The sender sends at most one `wt` ping per UTC day. It suppresses sending for development builds, in CI, with `DO_NOT_TRACK=1`, after `shll telemetry disable`, and until 24 hours after the one-time notice. The notice appears on terminal stderr. Telemetry leaves stdout and command exit codes untouched, including when a send fails.

Constitution v1.2.0, Principle I permits the sender to keep the install ID and opt-out in `$HOME/.config/shll/telemetry.json` and send markers and the notice record in `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`). The toolkit owns these files. Worktree commands derive their behavior independently of telemetry state, and the exception is limited to telemetry.

### Requirement: Invocation filtering

The sender's housekeeping filter skips `shell-init`, `completion`, `__complete`, `help-dump`, `help`, `version`, `update`, and help or version flags (`--help`, `-h`, `--version`). `wt` applies `notUse` before calling the sender. The check reads `os.Args[1:]` and skips an invocation when the first argument is `skill` or `-v`, or when it is `open` and the literal arguments `--list` and `--json` both occur before `--`, in either order.

The registry check matches argument tokens without interpreting Cobra's boolean values. `wt open --list=true --json` is eligible, while `wt open --list --json --json=false` is skipped. The plain `wt open --list` table, bare `wt`, and delegated calls such as `wt create`, `wt delete`, `wt open <path>`, and `wt list --json` are eligible, subject to the sender's rules. See the [skill command](/wt-cli/skill-command-contract.md) and [app registry](/wt-cli/open-list-contract.md).

### Requirement: Bounded wait on command exit

In `src/cmd/wt/main.go`, `main` exits with the code from `withPing(version, os.Args[1:], execute)`. For eligible arguments, `withPing` starts telemetry alongside the command with tool name `wt` and the binary's stamped version. It registers `ping.Wait` with `wt.BeforeExit` before invoking `execute` and calls `ping.Wait` before returning the command's exit code. A wait on a nil run is a no-op, and an in-flight send can hold exit for at most 300 ms.

`wt.BeforeExit` stores one hook, replacing any earlier registration. `wt.Exit(code)` runs the hook before exiting with the requested code. `wt.ExitWithError` prints the command error and then calls `wt.Exit`. Ordinary direct exits in `create`, `delete`, `init`, and `update` use `wt.Exit`. When the SIGINT/SIGTERM rollback handler in `create` or `delete` takes the process exit, it calls `wt.ExitNow(130)` after cleanup and skips the hook. An in-flight send can be abandoned on that path.

### Requirement: Isolated tests and exit guard

`src/cmd/wt/telemetry_test.go` drives `withPing` with a local `httptest` collector, a temporary home via `telemetrytest.Isolate`, and a fixed clock via `telemetrytest.SetNow` for the daily limit tests. The tests cover daily deduplication, command exit codes, opt-out, development versions, and invocation filtering. A child test process exercises `wt.ExitWithError` and verifies delivery and the exit code. The child requires a loopback collector IP before enabling the sender. The collector counts requests and checks the tool and version fields.

`TestExit_NoBareOsExit` checks non-test Go files under `src/` for direct `os.Exit` references and allows them in `cmd/wt/main.go` and `internal/worktree/errors.go`. `TestExit_BeforeExitHook` uses child processes to verify that `Exit` runs the registered hook and `ExitNow` bypasses it, with both preserving the supplied code.

## Design Decisions

### Reuse the toolkit sender

**Decision**: Keep `withPing` in `cmd/wt` as process wiring and delegate telemetry policy and I/O to the shared Go module.

**Why**: A single sender applies the same opt-out, notice, and daily limit across toolkit tools.

**Rejected**: A local sender would duplicate those guarantees and could diverge from toolkit policy.

*Introduced by*: `261206-ue1i-telemetry-ping`

### Wait at the process exit boundary

**Decision**: Wait when the command returns or takes a `wt.Exit` path. Keep signal-driven rollback exits immediate after cleanup.

**Why**: Direct process exits bypass deferred functions. A wait in a signal-handler goroutine would let the command goroutine continue mutating worktrees after the interrupt.

**Rejected**: A deferred wait in `main` misses direct exits. Waiting on signal-handler exits delays process shutdown while command work can continue.

*Introduced by*: `261206-ue1i-telemetry-ping`
