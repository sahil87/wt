# Intake: Hidden `wt serve --stdio` NDJSON v1 Worker

**Change**: 261216-voyi-wt-serve-stdio-worker
**Created**: 2026-12-16

## Origin

> Execute step W1 (Extract newRootCmd() + add hidden wt serve --stdio NDJSON v1 worker in src/cmd/wt/ + os.Exit audit + tests) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-zero-overhead-ipc-and-custom-tmux.md. Read the whole plan first (Decisions, Frozen Contract, Rules, and W1 Spec bind you), then implement only W1.

Initiated as Wave 1 unit **W1** of the cross-repo Zero-Overhead IPC plan (`/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-zero-overhead-ipc-and-custom-tmux.md`). All architectural decisions and the NDJSON v1 wire protocol are frozen in that plan and reproduced verbatim below so this intake is self-contained for downstream planning and implementation.

## Why

HexoKit orchestrates `wt` alongside `gig`, `fab`, and `hop` via subprocess calls — for example, `wt open --list --json` on every `GET /api/open-apps` and again on `POST /api/open`, plus `wt create` / `wt list` / `wt delete` from riff and autopilot. Every invocation today pays a cold `fork+exec` of the Go binary (3–16 ms on Linux, 15–50 ms on macOS).

Without a persistent worker mode in `wt`:
- HexoKit's `internal/stdioexec` pool falls back to cold `exec.CommandContext` for every `wt` call, leaving `wt` as a latency bottleneck on hot paths.
- Subcommands inside `src/cmd/wt/` currently terminate the process via `wt.Exit` / `wt.ExitWithError` (~69 call sites across 8 files), which cannot execute safely inside a long-lived worker process without killing it on the first error.

Adding a hidden `wt serve --stdio` NDJSON v1 worker (implemented standalone with Go stdlib, zero cross-repo Go module coupling) drops steady-state RPC latency from 3–50 ms to ~0.2–0.5 ms while preserving Constitution I (single binary, no hidden state, no network code), independent binary upgrades without rebuilding HexoKit, and full backward compatibility with every existing CLI invocation and toolkit standard (`--help`, `help-dump`).

## What Changes

### 1. Extract `newRootCmd() *cobra.Command` and Centralize Exit-Code Mapping (`src/cmd/wt/main.go`, `src/internal/worktree/errors.go`)

1. In `src/internal/worktree/errors.go`, add a typed exit-code error so subcommands can return typed exit codes via `RunE` instead of calling `os.Exit` / `wt.Exit`:
   ```go
   // ExitCodeError carries a typed CLI exit code returned from a Cobra RunE.
   // When Silent is true, the subcommand has already written its structured
   // diagnostic (e.g. via PrintError or PrintInitFailureBanner) to stderr and
   // the root handler MUST NOT print a duplicate error line.
   type ExitCodeError struct {
       Code   int
       Err    error
       Silent bool
   }

   func (e *ExitCodeError) Error() string {
       if e.Err != nil {
           return e.Err.Error()
       }
       return fmt.Sprintf("exit status %d", e.Code)
   }

   func (e *ExitCodeError) Unwrap() error { return e.Err }

   // NewExitError returns a silent ExitCodeError for the given typed code.
   func NewExitError(code int) error {
       return &ExitCodeError{Code: code, Silent: true}
   }

   // ReturnError prints a structured WtError to stderr and returns a silent
   // ExitCodeError with code. Drop-in replacement for ExitWithError in RunE.
   func ReturnError(code int, what, why, fix string) error {
       PrintError(what, why, fix)
       return &ExitCodeError{Code: code, Silent: true}
   }
   ```
   Keep existing exported helpers `wt.Exit`, `wt.ExitWithError`, `wt.ExitNow`, and `wt.BeforeExit` intact in `src/internal/worktree/errors.go` so `TestExit_BeforeExitHook`, `TestWithPing_WaitsOnExitPaths`, and SIGINT/SIGTERM signal handlers (`wt.ExitNow(130)`) remain unaffected.

2. In `src/cmd/wt/main.go`:
   - Extract `newRootCmd() *cobra.Command` constructing a fresh root `*cobra.Command` with the exact existing metadata (`Use`, `Short`, `Long`, `Version: version`, `SilenceUsage: true`, `SilenceErrors: true`) and registering all subcommands:
     `createCmd()`, `listCmd()`, `openCmd()`, `goCmd()`, `deleteCmd()`, `initCmd()`, `shellInitCmd()`, `updateCmd()`, `skillCmd()`, `helpDumpCmd()`, and the new hidden `serveCmd()`.
   - Add a shared helper `mapRootError(err error, errOut io.Writer) int`:
     - `err == nil` → return `wt.ExitSuccess` (`0`).
     - `var exitErr *wt.ExitCodeError; errors.As(err, &exitErr)`:
       - if `!exitErr.Silent && exitErr.Err != nil`, write `fmt.Fprintf(errOut, "%s\n", exitErr.Err)`
       - return `exitErr.Code`
     - any other non-nil error (e.g., Cobra unknown flag, `cobra.NoArgs` violation, subcommand plain error) → `fmt.Fprintf(errOut, "%s\n", err)` and return `wt.ExitGeneralError` (`1`), preserving exact existing CLI exit-code and stderr behavior.
   - Update `execute()` to construct `root := newRootCmd()`, run `err := root.Execute()`, and return `mapRootError(err, os.Stderr)`.

### 2. Audit and Convert `wt.Exit` / `wt.ExitWithError` Calls in Subcommands (`src/cmd/wt/*.go`)

Audit all 8 subcommand files under `src/cmd/wt/` so NO subcommand `RunE` or helper reachable from `RunE` calls `os.Exit`, `wt.Exit`, or `wt.ExitWithError`:

- `src/cmd/wt/open.go` (18 `wt.ExitWithError` sites)
- `src/cmd/wt/list.go` (9 `wt.ExitWithError` sites)
- `src/cmd/wt/create.go` (`fail(...)` helper + 41 call sites, `exitInitFailed(...)`, and `wt.Exit` sites)
  - Convert `fail` and `exitInitFailed` to return `error` (`return fail(...)`, `return exitInitFailed(...)`).
  - Carefully verify `defer` blocks in `create.go` (including the comment around line 739 where previous code noted `os.Exit` skipped deferred functions) so returning an error produces identical rollback/cleanup/stderr behavior on every path.
  - Clean up the `signal.Notify(sigCh, ...)` goroutine on `RunE` return (`signal.Stop(sigCh)` + close with `sync.Once`, checking `_, ok := <-sigCh` before acting) so sequential `create` calls inside a worker do not leak goroutines or leave stale rollback handlers registered. Keep `wt.ExitNow(130)` inside the signal handler when an actual signal arrives.
- `src/cmd/wt/delete.go` (26 `wt.Exit` / `wt.ExitWithError` sites)
  - Convert helper functions (`deleteSingleWorktree`, etc.) to return `error`.
  - For user-cancellation paths in `handleUncommittedChanges` and `handleUnpushedCommits` (currently `wt.Exit(wt.ExitSuccess)`), return `wt.NewExitError(wt.ExitSuccess)` so callers propagate the error and stop without continuing deletion, while `mapRootError` still maps it to exit code `0`.
  - Clean up the `signal.Notify(sigCh, ...)` goroutine on `RunE` return (`signal.Stop(sigCh)` + close, checking `_, ok := <-sigCh`), matching `create.go`. Keep `wt.ExitNow(130)` inside the signal handler.
- `src/cmd/wt/go.go` (6 `wt.ExitWithError` sites)
- `src/cmd/wt/init.go` (5 `wt.Exit` / `wt.ExitWithError` sites)
- `src/cmd/wt/shell_init.go` (2 `wt.ExitWithError` sites — preserve exact exit code `2` (`wt.ExitInvalidArgs`), empty stdout, and structured stderr message)
- `src/cmd/wt/update.go` (1 `wt.Exit` site for `update.ErrBrewNotFound` — return `wt.NewExitError(wt.ExitGeneralError)` so stderr stays single-line with no duplicate print)

Add an AST guard test (alongside or complementing `TestExit_NoBareOsExit` in `src/cmd/wt/telemetry_test.go` or `serve_stdio_test.go`) asserting that no non-test `.go` file under `src/cmd/wt/` calls `wt.Exit` or `wt.ExitWithError` (only `wt.ExitNow` from signal handlers is permitted).

### 3. Add Hidden `wt serve --stdio` NDJSON v1 Worker (`src/cmd/wt/serve_stdio.go`)

Register `serveCmd()` on `newRootCmd()` implementing the **Frozen NDJSON v1 Wire Protocol** verbatim:

#### CLI Surface
- Hidden Cobra subcommand: `Use: "serve"`, `Hidden: true`, `SilenceUsage: true`, `SilenceErrors: true`, `Args: cobra.NoArgs`.
- Boolean flag `--stdio` (default `false`).
- Must NOT appear in `wt -h` / `wt --help` or `wt help-dump` output (`TestHelpDump_EmitsValidEnvelope` must continue asserting exactly 9 visible subcommands).
- If `--stdio` is NOT set, write a concise usage error to stderr and return `&wt.ExitCodeError{Code: wt.ExitInvalidArgs, Silent: true}` (exit code `2`).

#### Framing & Stream Isolation
- Immediately on entry into `serve --stdio`:
  - Save original `protoIn := os.Stdin` and `protoOut := os.Stdout`.
  - Redirect `os.Stdout = os.Stderr` before entering the request loop so stray writes outside a request can never corrupt NDJSON framing on `protoOut`.
- Use `bufio.NewReaderSize(protoIn, 64*1024)` reading lines bounded at **16 MiB** (`16 << 20` bytes) per line (never `bufio.Scanner`'s 64 KiB default). Use a bounded line reader helper (e.g. `readBoundedLine`) that returns an error rather than allocating unbounded memory if a single line exceeds 16 MiB.
- Every protocol message is a single compact JSON object followed by `\n`, written to `protoOut` (via a `bufio.Writer` flushed after every message).

#### Startup Banner (Worker → Client, Line 1)
```json
{"protocol":1,"tool":"wt","version":"<version>"}
```
```go
type serveBanner struct {
    Protocol int    `json:"protocol"`
    Tool     string `json:"tool"`
    Version  string `json:"version"`
}
```
Emitted immediately on startup and flushed before reading `protoIn`.

#### Request & Response Wire Types
```go
type serveRequest struct {
    ID        uint64   `json:"id"`
    Args      []string `json:"args"`
    Dir       string   `json:"dir,omitempty"`
    Stdin     []byte   `json:"stdin_b64,omitempty"`
    EnvUnset  []string `json:"env_unset,omitempty"`
    TimeoutMS int      `json:"timeout_ms,omitempty"`
}

type serveResponse struct {
    ID       uint64 `json:"id"`
    ExitCode int    `json:"exit_code"`
    Stdout   []byte `json:"stdout_b64,omitempty"`
    Stderr   []byte `json:"stderr_b64,omitempty"`
}
```
Go's `encoding/json` marshals/unmarshals `[]byte` as standard base64 automatically, preserving byte-exact fidelity for arbitrary binary/ANSI/non-UTF-8 payloads.

#### Per-Request Execution Semantics (Sequential, 1 Request at a Time per Worker)
1. **Empty / whitespace lines**: skip or treat blank lines cleanly; malformed JSON responds with `exit_code: 2` (or exits cleanly if EOF) — handle decode error cleanly without crashing the loop.
2. **Recursive guard**: if `len(req.Args) > 0 && req.Args[0] == "serve"`, respond immediately with `ID: req.ID`, `ExitCode: wt.ExitInvalidArgs` (`2`), `Stderr: []byte("serve cannot be invoked recursively\n")`.
3. **Stdio capture**:
   - Create `os.Pipe()` pairs for stdout and stderr (`outR, outW`, `errR, errW`) and an `os.Pipe()` (or reader pipe fed by a goroutine writing `req.Stdin` then closing `inW`) for stdin.
   - Start concurrent drain goroutines on `outR` and `errR`, each capped at **16 MiB** (continuing to drain any excess bytes to discard so the writer never deadlocks on a full pipe buffer).
   - Swap `os.Stdin = inR`, `os.Stdout = outW`, `os.Stderr = errW` for the duration of the request, and restore the saved values (`in`, redirected stdout `origStderr`, `origStderr`) on `defer`, closing write ends before waiting on drain goroutines.
   - Captures BOTH `cmd.OutOrStdout()`/`cmd.ErrOrStderr()` AND raw `fmt.Print*`/`os.Stdout`/`os.Stderr` AND inherited child subprocess output cleanly without pipe deadlock.
4. **Working directory**:
   - Record `origDir, _ := os.Getwd()`.
   - If `req.Dir != ""`, call `os.Chdir(req.Dir)`. On error, respond immediately with `ID: req.ID`, `ExitCode: wt.ExitGeneralError` (`1`), `Stderr: []byte(err.Error() + "\n")`.
   - Restore `os.Chdir(origDir)` on `defer` (even if the command itself called `os.Chdir`, e.g., `delete.go` changing to main repo!). Always restoring `origDir` on `defer` prevents cwd leakage between requests even when `req.Dir == ""`.
5. **Environment unset**:
   - For each name in `req.EnvUnset`, record `(old, existed := os.LookupEnv(name))`, call `os.Unsetenv(name)`, and restore (`os.Setenv` if `existed`, else `os.Unsetenv`) in reverse order on `defer`.
6. **Context & timeout**:
   - Start with `ctx := context.Background()`; if `req.TimeoutMS > 0`, wrap with `context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)` and `defer cancel()`.
   - Pass via `root.SetContext(ctx)`.
7. **Fresh command tree**:
   - Construct `root := newRootCmd()`.
   - Bind `root.SetArgs(req.Args)`, `root.SetIn(inR)`, `root.SetOut(outW)`, `root.SetErr(errW)`.
   - Note: `root.SetArgs` must be called even when `req.Args` is empty (`[]string{}`) so Cobra does NOT fall back to `os.Args[1:]` (`["serve", "--stdio"]`)!
   - Execute `err := root.ExecuteContext(ctx)` and compute `exitCode := mapRootError(err, errW)`.
8. **Panic containment**:
   - Wrap request execution in a `defer recover()`.
   - On panic: close capture pipes, construct `serveResponse{ID: req.ID, ExitCode: wt.ExitGeneralError, Stderr: ...}` containing the panic message, write & flush to `protoOut`, and return `wt.NewExitError(wt.ExitGeneralError)` from `serveCmd`'s `RunE` so `main()` exits the worker process with code `1` (without calling bare `os.Exit` inside `serve_stdio.go`, preserving `TestExit_NoBareOsExit`).
9. **Clean shutdown**:
   - On `io.EOF` from `protoIn`, return `nil` from `serveCmd`'s `RunE` so the worker exits with code `0`.

### 4. Exclude `serve` from Telemetry (`src/cmd/wt/telemetry.go`, `src/cmd/wt/telemetry_test.go`)

- In `src/cmd/wt/telemetry.go`, update `notUse(args []string) bool` to also return `true` when `len(args) > 0 && args[0] == "serve"` (constant `serveVerb = "serve"`).
  - Rationale: `wt serve --stdio` is hidden daemon plumbing spawned by HexoKit (including for `wt open --list --json`, which `notUse` explicitly excludes from usage pings). Skipping `serve` avoids spurious pings and prevents the telemetry one-time notice from printing on stderr during worker startup.
- Update `TestNotUse_OnlyTheAppRegistry` and `TestWithPing_CountsUseAndSkipsPlumbing` in `src/cmd/wt/telemetry_test.go` to reflect `serve --stdio` returning `0` pings.

### 5. Comprehensive Tests (`src/cmd/wt/serve_stdio_test.go`)

Add `src/cmd/wt/serve_stdio_test.go` exercising both the compiled `wt` binary (end-to-end over stdin/stdout pipes, per Constitution IV) and in-process helpers:
- **Banner**: first line on stdout is valid JSON with `protocol == 1`, `tool == "wt"`, non-empty `version`.
- **Missing `--stdio`**: running `wt serve` without `--stdio` exits with code `2` and writes a usage error to stderr.
- **Hidden surface**: `wt -h` and `wt help-dump` do NOT include `serve` (existing `help_dump_test.go` stays green).
- **Round-trip requests over a single persistent worker**:
  - `["--version"]` → `exit_code == 0`, stdout matches `wt version ...`
  - `["open", "--list", "--json"]` → `exit_code == 0`, valid JSON array matching CLI output
  - `["list", "--json"]` with `dir` pointing at a `createTestRepo(t)` temp git repo → `exit_code == 0`, valid JSON worktree list; verify subsequent request with a different `dir` sees the second repo (proving cwd switching + restore)
  - `["--unknown-flag"]` → `exit_code != 0`, error captured in `stderr_b64`, worker stays alive and serves subsequent requests
  - `["shell-init"]` (missing arg) → `exit_code == 2` (`ExitInvalidArgs`), empty stdout, structured error on stderr, worker stays alive (proving `wt.ExitWithError` conversion!)
  - `["list"]` outside a git repo (`dir: t.TempDir()`) → `exit_code == 3` (`ExitGitError`), worker stays alive
  - `["serve", "--stdio"]` (recursive guard) → `exit_code == 2`, stderr contains `"serve cannot be invoked recursively"`, worker stays alive
  - `env_unset` test (e.g., passing `TMUX` in worker env and `env_unset: ["TMUX"]` on a request, verifying env is unset during request and restored afterward)
  - Empty `args: []` does not fall back to `os.Args[1:]` (`["serve", "--stdio"]`)
  - Large payload (>128 KiB) round-trip without pipe deadlock or 64 KiB scanner truncation
  - Clean EOF on stdin → worker exits with code `0`
- **Panic containment**: unit test verifying that a panic inside request execution flushes an `exit_code: 1` response with the panic message on stderr and signals the worker to exit `1`.
- **Steady-state latency benchmark**: `BenchmarkServeStdioRoundTrip` proving sub-millisecond steady-state round-trip over the pipe.
- **Race safety**: full `go test -race ./...` passes cleanly, including `TestBinary_LinksNoNetworkCode` and `TestExit_NoBareOsExit`.

## Affected Memory

- `wt-cli/serve-stdio-contract`: (new) Documents the hidden `wt serve --stdio` NDJSON v1 worker protocol, `newRootCmd()` factory, `ExitCodeError` return convention across subcommands, signal-handler cleanup, and test coverage.
- `wt-cli/telemetry-ping-contract`: (modify) Records that `notUse` excludes `serve` alongside `open --list --json`, and notes subcommands now return `*wt.ExitCodeError` through `main.go`'s `execute` path while `wt.Exit`/`wt.BeforeExit` remain intact.

## Impact

- **Modified files**:
  - `src/internal/worktree/errors.go` (add `ExitCodeError`, `NewExitError`, `ReturnError`; preserve existing `Exit`/`ExitWithError`/`ExitNow`/`BeforeExit`)
  - `src/cmd/wt/main.go` (extract `newRootCmd()`, add `mapRootError`, register `serveCmd()`)
  - `src/cmd/wt/telemetry.go` & `src/cmd/wt/telemetry_test.go` (exclude `serve` in `notUse`)
  - `src/cmd/wt/create.go`, `delete.go`, `go.go`, `init.go`, `list.go`, `open.go`, `shell_init.go`, `update.go` (replace `wt.Exit`/`wt.ExitWithError` with `ExitCodeError` returns; clean up `signal.Notify` goroutines in `create.go` and `delete.go`)
- **New files**:
  - `src/cmd/wt/serve_stdio.go`
  - `src/cmd/wt/serve_stdio_test.go`
- **Dependencies**: None (Go stdlib only; `TestBinary_LinksNoNetworkCode` remains satisfied).
- **Backward compatibility**: 100% backward-compatible with all existing CLI flags, exit codes, stdout/stderr formats, `wt -h`, and `wt help-dump`.

## Open Questions

None — all protocol, CLI surface, and architecture decisions are locked by the W1 plan and existing `wt` contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Implement the exact Frozen NDJSON v1 protocol (`serve --stdio`, banner `{"protocol":1,"tool":"wt","version":...}`, base64 stdin/stdout/stderr, 16 MiB cap, sequential execution, recursive guard, panic containment, EOF exit 0) | Locked verbatim by the cross-repo Zero-Overhead IPC plan (Frozen Contract + W1 Spec) | S:95 R:75 A:95 D:95 |
| 2 | Certain | Introduce `*wt.ExitCodeError` in `internal/worktree/errors.go` and convert all subcommand `wt.Exit` / `wt.ExitWithError` sites in `src/cmd/wt/` to return errors via `RunE`, while keeping `wt.Exit` / `wt.BeforeExit` / `wt.ExitNow` exported | Required by Frozen Contract §6.7, Constitution II & III, and existing `TestExit_BeforeExitHook` / `TestWithPing_WaitsOnExitPaths` / SIGINT handlers | S:90 R:80 A:95 D:90 |
| 3 | Certain | Place `serve_stdio.go` in `src/cmd/wt/` using Go stdlib only (no new modules, no network packages) | Specified explicitly by W1 Spec (`src/cmd/wt/serve_stdio.go`), plan Decisions (no shared Go module tag), and `TestBinary_LinksNoNetworkCode` | S:95 R:85 A:95 D:95 |
| 4 | Confident | Exclude `serve` in `telemetry.go`'s `notUse(args)` and update `telemetry_test.go` | Hidden daemon worker plumbing spawned by HexoKit (including for `open --list --json`, which `notUse` already excludes); avoids spurious pings and stderr notice on worker startup | S:65 R:85 A:75 D:75 |
| 5 | Certain | Return `wt.NewExitError(wt.ExitGeneralError)` from `serveCmd`'s `RunE` on panic containment instead of calling `os.Exit(1)` directly inside `serve_stdio.go` | Satisfies Frozen Contract §6.8 (worker exits 1 after flushing panic response) while preserving `TestExit_NoBareOsExit` without widening its allowlist | S:85 R:90 A:95 D:90 |
| 6 | Certain | Stop and close `signal.Notify` channels on `RunE` exit in `create.go` and `delete.go` | Prevents goroutine and stale-handler leaks when `create` or `delete` runs inside a long-lived worker, while keeping CLI SIGINT/SIGTERM behavior unchanged | S:80 R:85 A:95 D:90 |

6 assumptions (5 certain, 1 confident, 0 tentative, 0 unresolved).
