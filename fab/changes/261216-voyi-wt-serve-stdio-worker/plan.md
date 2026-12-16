# Plan: Hidden `wt serve --stdio` NDJSON v1 Worker

**Change**: 261216-voyi-wt-serve-stdio-worker
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Worker-internal caching — `--stdio` workers remain stateless per request (explicitly deferred by the cross-repo plan; can be added later without protocol changes).
- Shared cross-repo Go protocol module — the 20-line NDJSON v1 contract is implemented standalone with Go stdlib to preserve zero cross-repo release gates.
- Any visible CLI surface change — `wt -h`, `wt --help`, and `wt help-dump` MUST remain unchanged.

### Design Decisions

#### Typed `ExitCodeError` return path in `RunE`
**Decision**: Add `ExitCodeError`, `NewExitError`, and `ReturnError` in `src/internal/worktree/errors.go`, convert subcommand `wt.Exit` / `wt.ExitWithError` call sites in `src/cmd/wt/` to return `*wt.ExitCodeError` through `RunE`, and centralize exit-code mapping in `mapRootError(err, errOut)` in `src/cmd/wt/main.go`, while preserving `wt.Exit`, `wt.ExitWithError`, `wt.ExitNow`, and `wt.BeforeExit` for existing tests and SIGINT/SIGTERM signal handlers.
**Why**: Calling `os.Exit` inside a subcommand kills a persistent `wt serve --stdio` worker on the first non-zero exit. Returning typed errors satisfies Constitution II & III and lets both `execute()` and `serve --stdio` map every subcommand outcome identically without duplicating error rendering.
**Rejected**: Catching a panic sentinel inside `wt.Exit` — obscures control flow, risks skipping or mis-running `defer` blocks, and contradicts Constitution II's `RunE` error-return convention.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

#### Panic containment exits worker via `ExitCodeError`
**Decision**: On panic inside a `serve --stdio` request, recover, flush an `exit_code: 1` NDJSON response with the panic message on stderr, and return `wt.NewExitError(wt.ExitGeneralError)` from `serveCmd`'s `RunE` so `main()` exits with status `1`.
**Why**: Satisfies Frozen Contract §6.8 (the worker terminates with exit `1` so the client respawns a clean process) while preserving `TestExit_NoBareOsExit` without widening its allowlist beyond `cmd/wt/main.go` and `internal/worktree/errors.go`.
**Rejected**: Calling `os.Exit(1)` directly inside `serve_stdio.go` — violates `TestExit_NoBareOsExit`.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

#### Exclude `serve` from usage telemetry in `notUse`
**Decision**: Add `args[0] == "serve"` to `notUse(args)` in `src/cmd/wt/telemetry.go` alongside `open --list --json`.
**Why**: `wt serve --stdio` is hidden daemon plumbing spawned by HexoKit (including to serve `wt open --list --json`, which `notUse` explicitly excludes). Skipping `serve` prevents spurious usage pings and stops the one-time telemetry notice from writing to stderr on worker startup.
**Rejected**: Counting `serve --stdio` as a user invocation — would turn HexoKit's `open --list --json` queries into false usage pings.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

### wt-cli: Root Command Factory & Typed Exit Errors

#### R1: Re-entrant `newRootCmd()` factory and centralized error mapping
`src/cmd/wt/main.go` SHALL expose `newRootCmd() *cobra.Command` returning a fresh root Cobra command tree per call with all subcommands registered (including hidden `serveCmd()`), and `mapRootError(err error, errOut io.Writer) int` mapping `nil` to `wt.ExitSuccess` (`0`), `*wt.ExitCodeError` to its `Code` (printing `Err` to `errOut` only when `!Silent && Err != nil`), and any other error to `wt.ExitGeneralError` (`1`) with `fmt.Fprintf(errOut, "%s\n", err)`.

- **GIVEN** two separate calls to `newRootCmd()`
- **WHEN** each command tree executes different arguments and flags
- **THEN** neither tree shares mutable flag state with the other
- **AND** `mapRootError` produces identical exit codes and stderr output for both direct CLI `execute()` and `serve --stdio`

#### R2: Subcommands return `*wt.ExitCodeError` instead of terminating the process
`src/internal/worktree/errors.go` SHALL provide `ExitCodeError`, `NewExitError(code)`, and `ReturnError(code, what, why, fix)` while keeping `Exit`, `ExitWithError`, `ExitNow`, and `BeforeExit` intact. Every subcommand in `src/cmd/wt/` (`create.go`, `delete.go`, `go.go`, `init.go`, `list.go`, `open.go`, `shell_init.go`, `update.go`) MUST return `*wt.ExitCodeError` from `RunE` rather than calling `wt.Exit`, `wt.ExitWithError`, or `os.Exit` (only `wt.ExitNow(130)` inside SIGINT/SIGTERM handlers is permitted). An AST test SHALL enforce that no non-test file in `src/cmd/wt/` calls `wt.Exit` or `wt.ExitWithError`.

- **GIVEN** a subcommand failure such as `wt shell-init` (missing arg) or `wt list` outside a git repo
- **WHEN** executed directly via CLI or inside `wt serve --stdio`
- **THEN** the subcommand returns `*wt.ExitCodeError` with the exact typed exit code (`ExitInvalidArgs = 2`, `ExitGitError = 3`, etc.) and identical structured stderr output
- **AND** inside `wt serve --stdio`, the worker process stays alive to serve subsequent requests

#### R3: Signal-handler cleanup on `RunE` exit in `create` and `delete`
`src/cmd/wt/create.go` and `src/cmd/wt/delete.go` SHALL stop and close their `signal.Notify` channels on `RunE` exit (checking channel open state before executing rollback/exit) so running `create` or `delete` inside a long-lived worker leaks neither goroutines nor stale signal handlers, while preserving `wt.ExitNow(130)` when an actual SIGINT/SIGTERM arrives.

- **GIVEN** a `wt create` or `wt delete` invocation that completes normally or returns an error
- **WHEN** its `RunE` returns
- **THEN** its `signal.Notify` registration is stopped and its signal-listener goroutine exits cleanly

### wt-cli: Hidden `wt serve --stdio` NDJSON v1 Worker

#### R4: Hidden CLI surface, `--stdio` validation, framing, and startup banner
`src/cmd/wt/serve_stdio.go` SHALL register a hidden Cobra subcommand `serve` (`Hidden: true`, `SilenceUsage: true`, `SilenceErrors: true`, `Args: cobra.NoArgs`) with boolean flag `--stdio`. Invoking `wt serve` without `--stdio` MUST exit with code `2` (`wt.ExitInvalidArgs`). `serve` MUST NOT appear in `wt -h` or `wt help-dump`. On entry with `--stdio`, the worker MUST capture `protoIn := os.Stdin` and `protoOut := os.Stdout`, redirect `os.Stdout = os.Stderr`, immediately emit and flush `{"protocol":1,"tool":"wt","version":"<version>"}\n` on `protoOut`, and read requests from `protoIn` using a 64 KiB `bufio.Reader` bounded at 16 MiB per line (never `bufio.Scanner`'s 64 KiB default).

- **GIVEN** a compiled `wt` binary
- **WHEN** invoked as `wt serve --stdio`
- **THEN** line 1 on stdout is valid JSON `{"protocol":1,"tool":"wt","version":...}` flushed before stdin is read
- **AND** `wt serve` without `--stdio` exits with code `2`
- **AND** `wt -h` and `wt help-dump` omit `serve`

#### R5: Per-request NDJSON v1 execution semantics
For each JSON request `{"id":N,"args":[...],"dir":"...","stdin_b64":"...","env_unset":[...],"timeout_ms":N}` processed sequentially, `wt serve --stdio` SHALL:
1. Reject `len(req.Args) > 0 && req.Args[0] == "serve"` immediately with `exit_code: 2` and stderr `"serve cannot be invoked recursively\n"`.
2. Capture stdin, stdout, and stderr via `os.Pipe()` pairs with concurrent drain goroutines capped at 16 MiB (draining excess to discard so writers never deadlock), restoring `os.Stdin`/`os.Stdout`/`os.Stderr` on `defer`.
3. Save current working directory, `os.Chdir(req.Dir)` when `req.Dir != ""` (responding `exit_code: 1` with `err.Error()` on failure), and always restore the original working directory on `defer`.
4. Save and `os.Unsetenv` each variable in `req.EnvUnset`, restoring each in reverse order on `defer`.
5. Bind a `context.WithTimeout` when `req.TimeoutMS > 0` and execute a fresh `newRootCmd()` with `SetArgs(req.Args)` (even when empty so Cobra never reads `os.Args[1:]`), `SetIn`, `SetOut`, `SetErr`, and `ExecuteContext(ctx)`.
6. Emit `{"id":N,"exit_code":C,"stdout_b64":"...","stderr_b64":"..."}\n` flushed to `protoOut`.

- **GIVEN** a running `wt serve --stdio` worker receiving sequential requests across different `dir`, `env_unset`, `stdin_b64`, valid commands (`--version`, `open --list --json`, `list --json`), error commands, unknown flags, empty `args`, recursive `serve`, and >128 KiB payloads
- **WHEN** each request executes
- **THEN** each response matches the request `id`, captures exact base64 stdout/stderr bytes and exact CLI exit code, leaves no leaked cwd/env/stdio state for the next request, and completes cleanly on stdin EOF with exit code `0`

#### R6: Panic containment and clean EOF shutdown
If a panic occurs during request execution inside `wt serve --stdio`, the worker SHALL recover the panic, close capture pipes, emit and flush a response with `id: req.ID`, `exit_code: 1`, and the panic diagnostic in `stderr_b64`, and terminate the worker process with exit code `1` (via `*wt.ExitCodeError`, without bare `os.Exit`). On `io.EOF` from `protoIn`, the worker SHALL exit cleanly with code `0`.

- **GIVEN** a request handler that panics inside `serve --stdio`
- **WHEN** the panic is recovered
- **THEN** the client receives an `exit_code: 1` NDJSON response containing the panic message on stderr
- **AND** the worker process exits with code `1` so the client respawns a fresh worker

### wt-cli: Telemetry Plumbing Filter & Stdlib Isolation

#### R7: Exclude `serve` from usage telemetry and preserve zero network imports
`src/cmd/wt/telemetry.go`'s `notUse(args)` SHALL return `true` when `len(args) > 0 && args[0] == "serve"` so worker startup never records a telemetry ping or prints a one-time notice. `src/cmd/wt/serve_stdio.go` SHALL import Go stdlib packages only, keeping `TestBinary_LinksNoNetworkCode` green.

- **GIVEN** `withPing(releaseVersion, []string{"serve", "--stdio"}, runOK)`
- **WHEN** evaluated under `telemetrytest.Isolate`
- **THEN** zero telemetry pings are recorded
- **AND** `go list -deps ./cmd/wt` contains neither `net/http` nor `crypto/tls`

## Tasks

### Phase 1: Setup & Exit-Code Infrastructure

- [x] T001 Add `ExitCodeError`, `NewExitError`, and `ReturnError` to `src/internal/worktree/errors.go` (with unit tests in `src/internal/worktree/errors_test.go`), and extract `newRootCmd()` + `mapRootError()` in `src/cmd/wt/main.go` <!-- R1, R2 -->

### Phase 2: Core Implementation

- [x] T002 Audit and convert all `wt.Exit` / `wt.ExitWithError` call sites in `src/cmd/wt/{open,list,go,init,shell_init,update,create,delete}.go` to return `*wt.ExitCodeError` via `RunE`, verify `defer` semantics in `create.go`/`delete.go`, and clean up `signal.Notify` goroutines on `RunE` exit <!-- R2, R3 -->
- [x] T003 Implement hidden `wt serve --stdio` NDJSON v1 worker in `src/cmd/wt/serve_stdio.go` and register `serveCmd()` on `newRootCmd()` in `src/cmd/wt/main.go` <!-- R4, R5, R6 -->

### Phase 3: Integration, Guards & Verification

- [x] T004 Exclude `serve` in `src/cmd/wt/telemetry.go`'s `notUse(args)`, update `src/cmd/wt/telemetry_test.go`, and add an AST guard ensuring no non-test file in `src/cmd/wt/` calls `wt.Exit` or `wt.ExitWithError` <!-- R2, R7 -->
- [x] T005 Add comprehensive end-to-end tests, panic-containment unit test, and steady-state benchmark in `src/cmd/wt/serve_stdio_test.go`, and verify `go test -race ./...` passes cleanly <!-- R4, R5, R6 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `newRootCmd()` constructs a fresh root Cobra tree per call with all subcommands registered and `mapRootError()` maps `nil`, `*wt.ExitCodeError`, and generic errors consistently
- [x] A-002 R2: `ExitCodeError`, `NewExitError`, and `ReturnError` exist in `src/internal/worktree/errors.go`; `wt.Exit`, `wt.ExitWithError`, `wt.ExitNow`, and `wt.BeforeExit` remain intact; all 8 subcommand files in `src/cmd/wt/` return `*wt.ExitCodeError` with zero `wt.Exit`/`wt.ExitWithError` calls remaining
- [x] A-003 R3: `create.go` and `delete.go` stop and close their `signal.Notify` channels on `RunE` exit without changing SIGINT/SIGTERM `wt.ExitNow(130)` behavior
- [x] A-004 R4: `wt serve --stdio` is hidden from `wt -h` and `wt help-dump`, rejects missing `--stdio` with exit code `2`, isolates `os.Stdout`, emits banner `{"protocol":1,"tool":"wt","version":...}` on line 1, and reads lines bounded at 16 MiB
- [x] A-005 R5: Sequential requests execute with pipe stdio capture (16 MiB cap, deadlock-free), `dir` chdir + restore, `env_unset` + restore, `timeout_ms` context, fresh `newRootCmd()` with explicit `SetArgs`, recursive `serve` guard (`exit_code: 2`), and base64 stdout/stderr responses
- [x] A-006 R6: Panic inside request execution flushes an `exit_code: 1` response with panic diagnostic and exits the worker with code `1` (without bare `os.Exit`); stdin EOF exits cleanly with code `0`
- [x] A-007 R7: `notUse` in `src/cmd/wt/telemetry.go` skips `serve`, and `TestBinary_LinksNoNetworkCode` + `TestExit_NoBareOsExit` pass

### Behavioral Correctness

- [x] A-008 R2: All existing CLI subcommand unit and integration tests (`create`, `delete`, `go`, `init`, `list`, `open`, `shell-init`, `skill`, `update`, `help-dump`, `telemetry`, `version`) pass unchanged under `go test -race ./...`

### Scenario Coverage

- [x] A-009 R4: `src/cmd/wt/serve_stdio_test.go` verifies banner, missing `--stdio` exit `2`, hidden from `-h` and `help-dump`, and EOF exit `0`
- [x] A-010 R5: `src/cmd/wt/serve_stdio_test.go` verifies `--version`, `open --list --json`, `list --json` with `dir` switching, unknown flags, `shell-init` exit `2`, non-repo `list` exit `3`, recursive `serve` exit `2`, `env_unset` + restore, empty `args`, >128 KiB payload, and steady-state latency benchmark
- [x] A-011 R6: `src/cmd/wt/serve_stdio_test.go` verifies panic containment response and exit code `1`

### Edge Cases & Error Handling

- [x] A-012 R5: Invalid `dir` returns `exit_code: 1` with error message on stderr while keeping worker alive; malformed JSON request or >16 MiB line is handled cleanly without crashing or OOMing; cwd is always restored even when a subcommand calls `os.Chdir`

### Code Quality

- [x] A-013 Pattern consistency: New code follows existing `src/cmd/wt/` and `src/internal/worktree/` naming, error-handling, and test-helper conventions
- [x] A-014 No unnecessary duplication: Shared error mapping (`mapRootError`) and `newRootCmd()` are reused by both `execute()` and `serve_stdio.go`
- [x] A-015 Focused functions & named constants: `serve_stdio.go` decomposes framing, stdio capture, request execution, and banner/response encoding into focused functions with named constants (no god functions >50 lines without clear reason, no magic numbers)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/worktree/errors.go:157-182` (`ExitWithError`, `Exit`, `BeforeExit`) and `src/cmd/wt/telemetry.go:47` (`wt.BeforeExit(ping.Wait)`) — zero non-test subcommand callers remain after migrating `src/cmd/wt/` to `*wt.ExitCodeError` returns (kept intentionally per R2 for existing tests `TestExit_BeforeExitHook` and `TestWithPing_WaitsOnExitPaths`; candidate for follow-up cleanup if those tests are retired).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Name the new typed error helpers `ExitCodeError`, `NewExitError`, and `ReturnError` in `src/internal/worktree/errors.go` | Follows the existing `ExitWithError` / `PrintError` naming convention in `errors.go` and keeps `cmd/` thin per Constitution V | S:85 R:90 A:95 D:85 |
| 2 | Certain | Always save and restore `os.Getwd()` around every `serve --stdio` request even when `req.Dir == ""` | Subcommands such as `delete.go` call `os.Chdir` to the main repo; unconditional restore prevents cross-request cwd leakage | S:85 R:95 A:95 D:95 |
| 3 | Confident | Skip empty/whitespace-only lines on `protoIn` and return `exit_code: 2` with decode error on malformed JSON lines while keeping the worker loop alive | Standard resilient NDJSON framing; avoids crashing a worker on trailing blank lines while surfacing malformed client frames clearly | S:65 R:90 A:85 D:80 |

3 assumptions (2 certain, 1 confident, 0 tentative).
