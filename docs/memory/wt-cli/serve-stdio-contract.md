---
type: memory
description: "Contract for the hidden `wt serve --stdio` NDJSON v1 worker — CLI framing, startup banner, per-request stdio/dir/env/timeout isolation, recursive guard, panic containment, `newRootCmd()` factory, and `*wt.ExitCodeError` subcommand return convention."
---
# wt-cli: Serve Stdio Contract

**Domain**: wt-cli

## Overview

`wt serve --stdio` runs a persistent, stateless NDJSON v1 worker over stdin and stdout so external orchestrators (such as HexoKit's `stdioexec` pool) can execute `wt` commands in ~0.1–0.3 ms without paying a cold `fork+exec` per invocation. The protocol is implemented standalone with Go stdlib in `src/cmd/wt/serve_stdio.go` and adds no visible CLI surface or network dependencies.

## Requirements

### Requirement: Hidden CLI surface, `--stdio` validation, and framing isolation

`wt serve` SHALL be registered on `newRootCmd()` as a hidden Cobra subcommand (`Hidden: true`, `SilenceUsage: true`, `SilenceErrors: true`, `Args: cobra.NoArgs`) with boolean flag `--stdio`. Invoking `wt serve` without `--stdio` MUST write a usage message to stderr and exit with `wt.ExitInvalidArgs` (`2`). Because the command is hidden, it MUST NOT appear in `wt -h` or `wt help-dump`.

On entry with `--stdio`, `runServeStdio` MUST capture the original `os.Stdin` and `os.Stdout` as protocol streams (`protoIn`, `protoOut`), redirect `os.Stdout` to `os.Stderr` before entering the request loop, and immediately emit and flush the startup banner as line 1 on `protoOut`:

```json
{"protocol":1,"tool":"wt","version":"<version>"}
```

Requests SHALL be read from `protoIn` using a 64 KiB `bufio.Reader` (`serveReaderBufSize`) with a bounded line reader capped at 16 MiB (`serveMaxPayloadBytes`). An oversized line is drained to its next newline so framing remains aligned and receives an `exit_code: 2` error response. Blank/whitespace lines are ignored; malformed JSON lines return `exit_code: 2` with a decode error on stderr while keeping the worker loop alive.

#### Scenario: Startup banner and missing `--stdio` flag

- **GIVEN** a built `wt` binary
- **WHEN** invoked as `wt serve --stdio`
- **THEN** line 1 on stdout is valid compact JSON with `protocol == 1`, `tool == "wt"`, and non-empty `version`, flushed before reading stdin
- **AND** invoking `wt serve` without `--stdio` exits `2` with empty stdout
- **AND** `wt -h` and `wt help-dump` omit `serve`

### Requirement: Sequential per-request execution semantics

Requests and responses use compact NDJSON lines with Go `encoding/json` base64 encoding for `[]byte` payloads:

```json
{"id":1,"args":["open","--list","--json"],"dir":"/path","stdin_b64":"","env_unset":["TMUX"],"timeout_ms":5000}
{"id":1,"exit_code":0,"stdout_b64":"...","stderr_b64":"..."}
```

For each request executed sequentially (one at a time per worker):

1. **Recursive guard**: If `len(req.Args) > 0 && req.Args[0] == "serve"`, the worker MUST respond immediately with `exit_code: 2` and stderr `"serve cannot be invoked recursively\n"`.
2. **Stdio capture**: `startStdioCapture` creates `os.Pipe()` pairs for stdin, stdout, and stderr, redirects `os.Stdin`/`os.Stdout`/`os.Stderr`, and drains stdout and stderr concurrently up to 16 MiB (discarding any overflow so pipe writers never deadlock), restoring process stdio on `defer`.
3. **Working directory**: `applyRequestDir` records `os.Getwd()`, calls `os.Chdir(req.Dir)` when `req.Dir != ""` (returning `exit_code: 1` with `err.Error()` on failure), and always restores the saved working directory on `defer` even when `req.Dir == ""` (guarding against subcommands like `delete` that call `os.Chdir`).
4. **Environment unset**: `applyEnvUnset` saves and unsets each variable in `req.EnvUnset` and restores all entries in reverse order on `defer`.
5. **Context and fresh command tree**: When `req.TimeoutMS > 0`, execution binds a `context.WithTimeout`. A fresh `newRootCmd()` is constructed per request with explicit `SetArgs(args)` (always non-nil, using `[]string{}` when empty so Cobra never falls back to `os.Args[1:]`), `SetIn`, `SetOut`, `SetErr`, and `ExecuteContext(ctx)`. Errors map through `mapRootError(err, cap.errW)`.

#### Scenario: Isolated multi-request worker session

- **GIVEN** a running `wt serve --stdio` worker
- **WHEN** it receives sequential requests varying `dir`, `env_unset`, `stdin_b64`, valid commands, unknown flags, subcommand errors, recursive `serve`, invalid `dir`, empty `args`, and >128 KiB payloads
- **THEN** each response matches its request `id` with byte-exact base64 stdout/stderr and exact CLI exit code
- **AND** no cwd, environment, or stdio state leaks between requests

### Requirement: Panic containment and clean EOF shutdown

If a panic occurs during request execution, `executeServeRequest` MUST recover it, finish stdio capture, emit and flush a response with `id: req.ID`, `exit_code: 1`, and the panic message appended to `stderr_b64`, and terminate the worker process with exit code `1` by returning `wt.NewExitError(wt.ExitGeneralError)` from `serveCmd`'s `RunE`. On `io.EOF` from `protoIn`, `runServeStdio` returns `nil` and the worker exits `0`.

#### Scenario: Panic terminates worker after flushing error response

- **GIVEN** a request that panics inside `RunE`
- **WHEN** the panic is recovered
- **THEN** the worker flushes an `exit_code: 1` response containing `"panic: ..."` on stderr
- **AND** the worker stops reading further requests and exits with status `1`

### Requirement: Re-entrant `newRootCmd()`, `*wt.ExitCodeError`, and signal cleanup

`src/cmd/wt/main.go` exposes `newRootCmd() *cobra.Command` and `mapRootError(err error, errOut io.Writer) int` shared by `execute()` and `serve_stdio.go`. `src/internal/worktree/errors.go` defines `ExitCodeError`, `NewExitError(code)`, and `ReturnError(code, what, why, fix)`. Every subcommand in `src/cmd/wt/` returns `*wt.ExitCodeError` via `RunE` instead of calling `os.Exit`, `wt.Exit`, or `wt.ExitWithError` (enforced by `TestExit_NoDirectSubcommandExit` and `TestExit_NoBareOsExit`). `create.go` and `delete.go` stop and close their `signal.Notify` channels on `RunE` return so repeated worker requests leak neither goroutines nor stale signal handlers while preserving `wt.ExitNow(130)` on actual SIGINT/SIGTERM.

## Design Decisions

### Typed `ExitCodeError` return path in `RunE`
**Decision**: Provide `ExitCodeError`, `NewExitError`, and `ReturnError` in `src/internal/worktree/errors.go`, return `*wt.ExitCodeError` from all subcommand `RunE` handlers in `src/cmd/wt/`, and centralize exit-code mapping in `mapRootError`, while keeping `wt.Exit`, `wt.ExitWithError`, `wt.ExitNow`, and `wt.BeforeExit` exported for existing tests and signal handlers.
**Why**: Terminating the process inside a subcommand kills a persistent `wt serve --stdio` worker on the first non-zero exit. Returning typed errors satisfies Constitution II & III and ensures identical exit codes and stderr output across direct CLI and worker invocations.
**Rejected**: Panicking with an internal sentinel inside `wt.Exit` — obscures control flow, risks mis-ordering deferred cleanups, and conflicts with Constitution II's `RunE` convention.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

### Panic containment exits worker via `ExitCodeError`
**Decision**: Return `wt.NewExitError(wt.ExitGeneralError)` from `serveCmd`'s `RunE` after flushing the panic response instead of calling `os.Exit(1)` directly inside `serve_stdio.go`.
**Why**: Satisfies the wire contract's requirement that the worker exit `1` after a panic so the client respawns a clean process, while keeping `TestExit_NoBareOsExit`'s allowlist strictly limited to `cmd/wt/main.go` and `internal/worktree/errors.go`.
**Rejected**: Calling `os.Exit(1)` directly in `serve_stdio.go` — violates `TestExit_NoBareOsExit`.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

### Standalone Go stdlib implementation
**Decision**: Implement the NDJSON v1 protocol directly in `src/cmd/wt/serve_stdio.go` using Go stdlib only, with no shared cross-repo protocol module.
**Why**: Eliminates cross-repo `GOPROXY` release coupling across toolkit binaries and preserves `TestBinary_LinksNoNetworkCode`.
**Rejected**: Importing a shared protocol package from another repo — creates cross-repo release gates for independent binary upgrades.
*Introduced by*: 261216-voyi-wt-serve-stdio-worker

## Cross-references

- Source: `src/cmd/wt/serve_stdio.go`, `src/cmd/wt/main.go`, `src/internal/worktree/errors.go`.
- Tests: `src/cmd/wt/serve_stdio_test.go` (round-trip, `env_unset`, large binary payload, panic containment, timeout context, bounded line reader, steady-state benchmark), `src/cmd/wt/telemetry_test.go` (`TestExit_NoDirectSubcommandExit`, `TestExit_NoBareOsExit`, `TestBinary_LinksNoNetworkCode`), `src/internal/worktree/errors_test.go` (`TestExitCodeError`).
- Sibling memory: [telemetry-ping-contract](/wt-cli/telemetry-ping-contract.md), [help-dump-contract](/wt-cli/help-dump-contract.md), [shell-init-contract](/wt-cli/shell-init-contract.md).
