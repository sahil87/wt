# Plan: Usage telemetry ping

**Change**: 261206-ue1i-telemetry-ping
**Intake**: `intake.md`

> Adopted change — code authored off-pipeline. Apply was skipped; this plan is reverse-engineered from the branch diff to feed hydrate.

## Requirements

### The ping and its wiring (`src/cmd/wt/telemetry.go`, `src/cmd/wt/main.go`)

`wt` reports that it was used through the toolkit's shared sender, `github.com/sahil87/shll/src/telemetry` v0.1.0, and contains no sending logic of its own. `main` is one line: it exits with whatever `withPing(version, os.Args[1:], execute)` returns. `execute` is the former body of `main`; it builds the command tree, runs it, and returns the exit code.

`withPing` starts the ping under the tool name `wt` with the stamped version, registers the ping's `Wait` to run before any exit, runs the command, waits, and returns the command's exit code. The sender decides everything else: at most one ping per UTC day, nothing from a development build, in CI, with `DO_NOT_TRACK` set, after `shll telemetry disable`, or within 24 hours of its one-time notice. It returns no error and prints nothing but that notice (stderr, on a terminal), so no command's stdout or exit code changes. `Wait` holds the process at most 300 ms, and only for a ping in flight.

### What counts as use (`notUse` in `src/cmd/wt/telemetry.go`)

The sender skips `shell-init`, `completion`, `help-dump`, `help`, `version`, `update`, and any `--help`, `-h` or `--version`. `wt` skips three more by not starting a ping at all: `wt skill` (the static agent briefing, whose contract requires empty stderr), `wt open --list --json` (the app registry HexoKit's server reads to fill its own menu), and `wt -v` (cobra's shorthand for `--version`). The check reads the arguments only: the first is `skill` or `-v`, or the first is `open` and both `--list` and `--json` appear before any `--`. The registry match is on that documented spelling; another spelling of the flags counts as use.

Every other invocation counts, including the ones other tools make to do real work for the user (`wt create`, `wt delete`, `wt open <path>`, `wt list --json`), the human `wt open --list` table, and bare `wt`.

### One exit function (`src/internal/worktree/errors.go`, `src/cmd/wt/*.go`)

`wt.BeforeExit(fn)` registers a function, and `wt.Exit(code)` runs it and then ends the process with the code. `wt.ExitWithError` ends through `wt.Exit`, and the direct exits a command takes on its own goroutine in `create.go`, `delete.go`, `init.go` and `update.go` are `wt.Exit` with the same codes.

`wt.ExitNow(code)` ends the process at once without running the registered function. The SIGINT/SIGTERM handlers in `create.go` and `delete.go` use it for their exit 130: they run on their own goroutine while the command is still working on the main one, so an interrupt must not wait for a ping.

The only `os.Exit` calls left are the ones inside `wt.Exit` and `wt.ExitNow` and the one in `main`, which follows `withPing`'s own wait. Exit codes are unchanged.

### Tests (`src/cmd/wt/telemetry_test.go`)

The tests drive `withPing` against a local server, isolated with `telemetrytest.Isolate` and a fixed clock. They cover: a release version pings once per day as `wt` (nothing on a second run that day, one more the next day); the command's exit code is returned; `DO_NOT_TRACK=1` sends nothing; a development build sends nothing; housekeeping and the three skipped invocations send nothing while real use sends one. A child-process test shows the ping is waited for when the command leaves through `wt.ExitWithError`; the child refuses a collector address that is not loopback. A guard test fails on any `os.Exit` call outside `main.go` and `errors.go`. In `src/internal/worktree/errors_test.go`, a child-process test shows `Exit` runs the registered function and `ExitNow` does not, each keeping the exit code. No test reaches the real endpoint or prints a payload.

### Dependency (`src/go.mod`, `src/go.sum`)

`github.com/sahil87/shll/src/telemetry` v0.1.0 is a direct requirement. It uses the standard library only. It brings `net/http` into the binary, which grows by about 6.2 MB.

### Constitution, README and spec

Constitution Principle I has one carve-out for the sender's files (`$HOME/.config/shll/telemetry.json` and `$XDG_STATE_HOME/shll/telemetry/`): they belong to the toolkit, no `wt` command reads them to decide what it does, the ping is not a runtime dependency, and the carve-out must not be widened. The constitution is version 1.2.0, amended 2026-12-06.

`README.md` ends with a Telemetry section: what is sent, when nothing is sent, how to turn it off (`shll telemetry disable` or `DO_NOT_TRACK=1`), and absolute links to the public numbers and the payload contract.

`docs/specs/cli-surface.md` names `wt.Exit(wt.ExitInitFailed)` where it named `os.Exit`.

## Tasks

- [x] Adopted: implementation authored outside the pipeline (see branch `261206-ue1i-telemetry-ping`, formerly `telemetry-ping`). <!-- rework: review cycle 1 — signal-handler exits must not wait for the ping (wt.ExitNow); `wt -v` skipped; exit-test child accepts a loopback collector only -->

## Acceptance

- [x] Adopted: code already authored; a diff-only review runs in this pipeline.

## Assumptions

0 assumptions.

## Deferred Findings

- should-fix — `src/cmd/wt/telemetry.go:76` — The literal flag scan counts `wt open --list=true --json` and skips the human table from `wt open --list --json --json=false`. The change owner deferred this finding and retained the documented launcher spelling.
- should-fix — `src/cmd/wt/telemetry_test.go:179` — An inherited `WT_TEST_PING_EXIT_COLLECTOR` containing a loopback URL still selects child mode in the parent test process. It can POST to an unrelated local service and exit the package tests with code 3. Pass the collector URL as a child-only argument and keep the loopback check.
- should-fix — `src/internal/worktree/errors_test.go:445` — Any nonempty inherited `WT_TEST_EXIT_CHILD` makes the parent test process exit with code 7 before it runs the hook assertions. Pass the exit mode as a child-only argument.
