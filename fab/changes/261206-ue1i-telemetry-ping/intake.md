# Intake: Usage telemetry ping

**Change**: 261206-ue1i-telemetry-ping
**Created**: 2026-12-06

## Origin

> Adopted from the branch `telemetry-ping` (no PR yet; renamed to `261206-ue1i-telemetry-ping` for the pipeline). The code was authored off-pipeline and is being brought in via `/fab-adopt`.

The work was done to a written brief from the toolkit's orchestrator, acting for the repo owner: add the shared telemetry ping to `wt`, as every HexoKit tool is doing. The brief fixed these points, which are treated as confirmed for the adoption checkpoint (the owner was not available to confirm them interactively):

- Import the toolkit's sender, `github.com/sahil87/shll/src/telemetry@v0.1.0`, instead of writing any sending logic in `wt`.
- Start the ping in `main` under the tool name `wt` with the ldflags-stamped `version`, and wait for it on every path that ends the process, behind one small function of `wt`'s own that a test can drive.
- Count calls other tools make to get real work done; skip only invocations that are clearly plumbing.
- Make no other behaviour change.
- Amend Constitution Principle I with one narrow carve-out for the sender's files.
- Add a short Telemetry note to the README.
- Do not release: a release is what turns sending on for real users, and it needs the owner's explicit approval.

## Why

Every tool in the HexoKit toolkit reports, at most once per UTC day it is used, that it ran: its name, version, the machine's OS and CPU type, how it was installed, and a random ID shared by the tools on that machine. The numbers are public at https://telemetry.hexokit.com. Until this change `wt` sent nothing, so the toolkit's usage picture had no `wt` in it.

The rules for sending live in one Go module that each tool imports, so they exist once: at most one ping per day; nothing from a development build, in CI, with `DO_NOT_TRACK` set, or after `shll telemetry disable`; nothing until 24 hours after a one-time notice. Re-implementing any of that in `wt` would let the tools drift apart on exactly the rules a user relies on when opting out, so `wt` only wires the sender in.

Two things in `wt` needed care beyond the two library calls:

1. **`wt` leaves through `os.Exit` on most failure paths.** There were about a hundred exit sites (`wt.ExitWithError` and ten direct `os.Exit` calls). A ping started in `main` and waited for only at the end of `main` would be dropped on every one of them.
2. **Other programs run `wt`.** Some of those runs are real work for the user and should count. Others are a program asking `wt` about itself and should not, or every HexoKit dashboard user would be reported as a `wt` user.

## What Changes

### Dependency: `github.com/sahil87/shll/src/telemetry` v0.1.0

Added to `src/go.mod` as a direct requirement (`src/go.sum` gains its two lines).

**Justification for the new dependency.** It is the toolkit's own module, written for this purpose, and it depends on nothing outside the Go standard library (`go 1.21`), so it adds no third-party code to `wt`. The alternative, a copy of the sending rules inside `wt`, is what the shared module exists to prevent. The cost is binary size: the sender uses `net/http`, which `wt` did not link before, so the binary grows by about 6.2 MB (linux/amd64, `CGO_ENABLED=0`: 7,865,106 → 14,079,810 bytes).

The test helper package `github.com/sahil87/shll/src/telemetry/telemetrytest` is imported from test files only.

### The wiring: `src/cmd/wt/telemetry.go` and `main.go`

`main` becomes one line, and the former body of `main` moves unchanged into `execute() int`, which returns the exit code instead of calling `os.Exit`:

```go
func main() {
	os.Exit(withPing(version, os.Args[1:], execute))
}
```

`withPing` holds the two library calls:

```go
func withPing(version string, args []string, run func() int) int {
	var ping *telemetry.Run // Wait is safe on a nil *Run
	if !notUse(args) {
		ping = telemetry.Start(pingTool, version, args) // pingTool = "wt"
	}
	wt.BeforeExit(ping.Wait)
	code := run()
	ping.Wait()
	return code
}
```

`Start` returns at once; `Wait` holds the process at most 300 ms, and only when a ping is in flight. The sender never returns an error and prints nothing except its one-time notice (stderr, only on a terminal), so no `wt` command's stdout or exit code changes.

### One exit function: `wt.Exit` and `wt.BeforeExit` (`src/internal/worktree/errors.go`)

```go
func BeforeExit(fn func())  // registers fn, replacing any earlier registration
func Exit(code int)         // runs the registered fn, then os.Exit(code)
func ExitNow(code int)      // os.Exit(code) at once, without the registered fn
```

`ExitWithError` now ends with `Exit(code)`. Eight of the ten direct `os.Exit` calls in `src/cmd/wt/` (`create.go` ×2, `delete.go` ×4, `init.go`, `update.go`) become `wt.Exit` with the same codes.

The other two are the SIGINT/SIGTERM handlers in `create.go` and `delete.go`, which exit 130 from their own goroutine while the command is still running on the main one. They call `wt.ExitNow`, so an interrupt ends the process as immediately as it did before: a wait there would let `wt delete` start removing the next worktree, or `wt create` carry on after its rollback, in the 300 ms after Ctrl-C. (Review found this in the first version, which routed them through `wt.Exit`.) A ping in flight at that moment is abandoned and retried on a later run.

After the change the only `os.Exit` calls left are the ones inside `wt.Exit` and `wt.ExitNow` and `main`'s own, which follows `withPing`'s `Wait`.

Exit codes are unchanged (Constitution III). The only behaviour difference on the `wt.Exit` paths is the bounded wait for a ping in flight.

### What counts as use (`notUse`)

The sender already skips `shell-init`, `completion`, `__complete`, `help-dump`, `help`, `version`, `update`, and any `--help`/`-h`/`--version` (`telemetry.Housekeeping`). `wt` skips three more, by not calling `Start` at all:

| Invocation | Why it is not use |
|---|---|
| `wt skill` | The static agent briefing, read through `shll skill wt`: a program asking `wt` to describe itself, like `help`. Skipping it also keeps the skill contract's "stderr is empty on success" true on the one run that would print the sender's notice. |
| `wt open --list --json` | The app registry HexoKit's server reads to fill its own "open in" menu (launcher contract §2, the query form). Counting it would report every HexoKit dashboard user as a `wt` user. The match is on this documented spelling only; another spelling of the flags (`--list=true`) counts as use. |
| `wt -v` | Cobra's shorthand for the root's `--version`: the same version probe, under a spelling the sender's list does not carry. |

Everything else counts, including what other tools run on the user's behalf: `wt create` and `wt delete` from fab-kit and HexoKit, `wt open <path> [-a <app>]` from hop and HexoKit, `wt list --json` from hop, and the human `wt open --list` table. The check reads `os.Args[1:]` only: `args[0]` is `skill` or `-v`, or `args[0]` is `open` and both `--list` and `--json` appear before any `--`.

### Tests (`src/cmd/wt/telemetry_test.go`)

All through `withPing`, against a local `httptest` server, isolated with `telemetrytest.Isolate` (temporary `HOME`, `CI` and `DO_NOT_TRACK` cleared — CI sets `CI=true`, which would otherwise silence the sender) and a fixed clock (`telemetrytest.SetNow`). No test sends to the real endpoint and none prints a payload; the test server decodes only `tool` and `version`.

- A release version pings once, identifying itself as `wt`; a second run the same day sends nothing; the next day sends again.
- `withPing` returns the command's exit code.
- `DO_NOT_TRACK=1` sends nothing.
- A development build sends nothing (`dev`, and a `git describe` stamp such as `v0.1.8-6-g35ffb02`).
- A table of invocations: housekeeping (`shell-init zsh`, `--version`, `create --help`, `help-dump`, `update`) and the three `notUse` cases send nothing; `open --list`, a delegated `open <dir> -a code`, `create --non-interactive --json`, `list --json`, `go`, `delete`, `init` each send one.
- The exit path: the test re-runs itself as a child process that fails through `wt.ExitWithError` inside `withPing`, and asserts the child's exit code and that the ping arrived. Only a real process exit can show this. The child refuses any collector address that is not loopback before it switches the sender on.
- A guard that parses every non-test `.go` file under `src/` and fails on an `os.Exit` call outside `cmd/wt/main.go` and `internal/worktree/errors.go`, so a later bare `os.Exit` cannot silently skip the wait.

In `src/internal/worktree/errors_test.go`, a child-process test pins the two exit functions: `Exit` runs the registered function and exits with the code; `ExitNow` exits with the code without running it.

### Constitution Principle I: one carve-out (v1.1.0 → v1.2.0)

Principle I ("Single-Binary CLI, No Hidden State") says the CLI must not write hidden config files outside the repository. The sender keeps `$HOME/.config/shll/telemetry.json` (install ID and opt-out) and send markers plus the notice record under `$XDG_STATE_HOME/shll/telemetry/` (default `~/.local/state/shll/telemetry/`). The principle gains one paragraph that names those files, states that they belong to the toolkit and that no `wt` command reads them to decide what it does, states that the ping is not a runtime dependency, and says the carve-out covers telemetry alone and MUST NOT be widened. Version goes to 1.2.0 (a MINOR bump: guidance added, no principle removed or redefined), Last Amended to 2026-12-06.

### README: a Telemetry section

Added at the end of `README.md`: what is sent, when nothing is sent, that `shll telemetry disable` or `DO_NOT_TRACK=1` turns it off, and links to https://telemetry.hexokit.com and the payload contract (https://github.com/sahil87/shll/blob/main/src/telemetry/contract-v1.md). Checked against the `readme-extraction` standard: the head (H1, toolkit blockquote, badges) is untouched, both links are absolute, and no footer heading precedes the new section, so it is part of the slice the site pulls.

### Spec wording

`docs/specs/cli-surface.md` named `os.Exit(wt.ExitInitFailed)` as `wt init`'s exit call; it now reads `wt.Exit(wt.ExitInitFailed)`.

### Rules checked

- **Constitution II–VII**: no new subcommand or flag (II); exit codes unchanged (III); the wiring's tests sit beside it (IV); `withPing` and `notUse` are process wiring around `os.Args` and stay in `cmd/`, while the exit function sits beside `ExitWithError` in `internal/worktree` (V); nothing prompts (VI); shell integration is untouched (VII).
- **Test Integrity**: no implementation code exists only for tests. `withPing` takes `version`, `args`, and `run` because `main` supplies them.
- **`code-review.md` project rule** (tests must not leak side effects to the host): the new tests never launch the `wt` binary; the child process is the test binary itself, isolated by `telemetrytest.Isolate`, with its temporary directories under the parent test's. The existing integration tests build `wt` unstamped (`dev`), and a development build returns from `Start` before touching any file.
- **Toolkit standards**: `version` (no network on the `--version` path — housekeeping, `Start` returns at once), `shell-init` (stdout untouched; housekeeping), `skill` (stderr empty — skipped by `notUse`), `config-home` (`wt` still has no config file of its own; the sender's file is under shll's fixed `$HOME/.config/shll/`, and its state directory holds only droppable files), `install-composition` (a Go module import is not a formula dependency), `readme-extraction` (above), `pr-evidence` (at ship).

## Affected Memory

- `wt-cli/telemetry-ping-contract`: (new) the usage ping wiring — `withPing`, what counts as use and the two `notUse` skips, the `wt.Exit`/`wt.BeforeExit` exit function and the no-bare-`os.Exit` guard, the test approach (`telemetrytest.Isolate`, the child-process exit test), and the constitution carve-out.
- `wt-cli/toolkit-standards-conformance`: (modify) the constitution is now v1.2.0 with the telemetry carve-out; the README gained a section re-checked against `readme-extraction`; `config-home` still does not bind a `wt`-owned file.
- `wt-cli/skill-command-contract`: (modify) `wt skill` is excluded from the usage ping, which is what keeps "stderr empty on success" true.
- `wt-cli/open-list-contract`: (modify) `wt open --list --json` is excluded from the usage ping; the human `--list` table counts.
- `wt-cli/init-failure-contract`: (modify) the direct exits it describes are now `wt.Exit`, not `os.Exit`.
- `wt-cli/update-command-contract`: (modify) the brew-not-found direct exit is now `wt.Exit`.
- `wt-cli/create-output-phases`: (modify) the init-failure guard it quotes is now `wt.Exit`.

## Impact

- **Source**: `src/cmd/wt/telemetry.go` (new, ~95 lines), `src/cmd/wt/main.go`, `src/internal/worktree/errors.go` (+29 lines), and one-line `os.Exit` → `wt.Exit`/`wt.ExitNow` substitutions in `create.go`, `delete.go`, `init.go`, `update.go` (`update.go` drops its `os` import).
- **Tests**: `src/cmd/wt/telemetry_test.go` (new, ~260 lines), `src/internal/worktree/errors_test.go` (+46 lines).
- **Dependencies**: `src/go.mod`, `src/go.sum` (+1 module, standard library only).
- **Docs**: `README.md`, `fab/project/constitution.md`, `docs/specs/cli-surface.md`.
- **Binary size**: about +6.2 MB from `net/http` and TLS (see the dependency section).
- **Runtime**: a release build makes at most one HTTPS request per UTC day, beside the command; exit waits at most 300 ms for it. A development build, which is what the test suite and `just build` between tags produce, does nothing.
- **Release**: nothing is sent by any existing install until a release containing this change ships. Releasing is out of scope and needs the owner's approval.

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use the shared sender `github.com/sahil87/shll/src/telemetry@v0.1.0`; write no sending logic in `wt` | Fixed by the brief, and it is the module's stated purpose | S:95 R:85 A:95 D:95 |
| 2 | Certain | Tool name is exactly `wt`; the version passed is `main.version` | Fixed by the brief; `wt` is on the collector's allowlist in contract v1 | S:95 R:90 A:95 D:95 |
| 3 | Certain | Route every exit a command takes on its own goroutine through one `wt.Exit` with a registered function, instead of adding `Wait` at each of the ~100 exit sites; the two signal-handler exits stay immediate (`wt.ExitNow`) | The brief requires `Wait` on every path including `os.Exit` paths; one function plus a guard test keeps that true as code is added, and exit codes do not change. Waiting on an interrupt would let the command keep mutating, so that one path does not wait | S:80 R:80 A:85 D:75 |
| 4 | Confident | `wt open --list --json` does not count as use | HexoKit's server calls it to fill its own menu (`internal/wt/wt.go` `ListApps`); the brief asks to skip clear plumbing and names the launcher contract. An agent that lists and then launches is still counted by the launch | S:70 R:90 A:75 D:65 |
| 5 | Confident | `wt skill` does not count as use | It is a tool describing itself, like `help`, and the skill standard and `skill-command-contract` require empty stderr, which the sender's first-run notice would break. The sender's own list omits `skill`, so this is `wt`'s call and is reported for the owner to confirm or move into the shared list | S:60 R:90 A:65 D:55 |
| 6 | Certain | Everything else counts, including bare `wt`, the human `wt open --list`, and `wt list --json` | The brief says to count when unsure and to count work other tools do for the user | S:80 R:90 A:80 D:75 |
| 7 | Certain | The constitution amendment is a MINOR bump to 1.2.0 | A bounded exception was added and no principle was removed or redefined; shll's own constitution took a MINOR bump for the same carve-out | S:70 R:95 A:80 D:70 |
| 8 | Certain | The README note goes at the end, with absolute links | `readme-extraction` rules 2 and 5; the README has no footer heading that would cut it from the slice | S:85 R:95 A:90 D:85 |
| 9 | Certain | Change type is `feat` | A new capability a user can observe (the notice, the ping), not a refactor | S:75 R:95 A:85 D:80 |

9 assumptions (7 certain, 2 confident, 0 tentative, 0 unresolved).
