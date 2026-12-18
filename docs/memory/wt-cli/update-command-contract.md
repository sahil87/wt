---
type: memory
description: "`wt update` self-upgrade contract — delegates shll-managed and Homebrew-with-shll installs up to `shll update wt` with exit-code passthrough, retains a `/Cellar/` Homebrew fallback (SIGTERM-bounded metadata, unbounded `brew upgrade`) when `shll` is absent, keeps `--skip-brew-update` and `--no-brew-update` visible, degrades cleanly on dev builds, and ships `checksums.txt` on GitHub Releases."
---
# wt-cli: Update Command Contract

**Domain**: wt-cli

> Post-implementation behavior capture for `wt update` delegation, the `/Cellar/` Homebrew fallback, the `--skip-brew-update` / `--no-brew-update` flag surface, brew-handling safety, and release `checksums.txt` packaging.

This file documents the contract that `wt update` honors. Changes touching `src/cmd/wt/update.go`, `src/internal/update/update.go`, or `.github/workflows/release.yml` MUST preserve these invariants unless an explicit spec amendment supersedes them.

## Requirements

### Install-source classification and dispatch

`wt update` classifies the running binary via `os.Executable()` and `filepath.EvalSymlinks` (normalized with `filepath.ToSlash`) in `classifyInstallPath(self, real, shllHome string)`:

- **shll-managed (`installShll`)**: `self` or `real` contains `"/shll/libexec/"` or `"/shll/bin/"`, OR `SHLL_HOME` is non-empty and `self` or `real` sits under `<SHLL_HOME>/libexec/` or `<SHLL_HOME>/bin/`.
- **Homebrew-installed (`installBrew`)**: not shll-managed, and `real` contains `"/Cellar/"`.
- **Non-managed / dev build (`installNone`)**: neither of the above (e.g., `just local-install` in `~/.local/bin`, `go build`, or `go test`).

`update.Run` dispatches deterministically by install source and `exec.LookPath("shll")`:

| Binary install source | `exec.LookPath("shll")` | Behavior |
|---|---|---|
| `installShll` | Found (`shllPath`) | Delegate up to `shll update wt` |
| `installShll` | Not found | Print `wt update: shll not found on PATH.` to `errOut` and return `ErrShllNotFound` (`ExitGeneralError`) |
| `installBrew` | Found (`shllPath`) | Delegate up to `shll update wt` (migrating off Homebrew to direct `shll` installs) |
| `installBrew` | Not found | Execute the `/Cellar/` Homebrew fallback (`runBrewFallback`) |
| `installNone` | Either | Print manual-update guidance to `out` and return `nil` (exit `0`), invoking neither `shll` nor `brew` |

#### Scenario: shll-managed or Homebrew-with-shll install delegates to `shll update wt`

- **GIVEN** a `wt` binary classified as `installShll` or `installBrew` and `shll` on `PATH`
- **WHEN** `wt update` runs
- **THEN** `wt` invokes `exec.CommandContext(ctx, shllPath, "update", "wt")` with `os.Stdin`, `out`, and `errOut` streamed directly
- **AND** `brew` is never invoked

### Delegation stdio routing and exit-code passthrough

- `delegateToShll` binds `cmd.Stdin = os.Stdin`, `cmd.Stdout = out`, and `cmd.Stderr = errOut`. In production Cobra supplies `os.Stdout`/`os.Stderr` (`*os.File`), preserving TTY fd inheritance; unit tests pass `bytes.Buffer` to capture streams cleanly.
- On exit `0`, `Run` returns `nil`.
- On a non-zero exit (`*exec.ExitError`), `Run` returns `*DelegatedExitError{Code: exitErr.ExitCode()}`. `src/cmd/wt/update.go` detects `*update.DelegatedExitError` via `errors.As` and returns `wt.NewExitError(delegatedErr.Code)` (a silent `ExitCodeError` handled by `main.go:mapRootError`), propagating `shll`'s exact exit code without printing a duplicate error line and staying compatible with in-process callers (`wt serve --stdio`).
- On `ErrShllNotFound` or `ErrBrewNotFound`, `update.Run` prints exactly one diagnostic line (`wt update: shll not found on PATH.` or `wt update: brew not found on PATH.`) to `errOut` and `src/cmd/wt/update.go` returns `wt.NewExitError(wt.ExitGeneralError)`.
- `wt update` is prompt-free in every environment (TTY or non-TTY) and is classified as housekeeping by telemetry (see [telemetry-ping-contract](/wt-cli/telemetry-ping-contract.md)).

### Flag surface — `--skip-brew-update` visible contract flag, `--no-brew-update` visible alias

- `src/cmd/wt/update.go` registers **both** `--skip-brew-update` and `--no-brew-update` as visible, non-deprecated Cobra `BoolVar` flags bound to the same `skipBrewUpdate` bool (default `false`, long-form only, `Args: cobra.NoArgs`).
- Neither flag carries `MarkDeprecated` or emits warnings. `--skip-brew-update` appears literally in `wt update --help` (the toolkit `update` standard's frozen substring contract).
- When delegating to `shll update wt`, both flags are accepted as no-ops and are NOT forwarded to `shll`.
- When running the `/Cellar/` Homebrew fallback, `skipBrewUpdate == true` skips ONLY the internal `brew update --quiet` refresh; `brew info`, the up-to-date short-circuit, and `brew upgrade` still run.

### Non-managed / dev-build guidance

- For `installNone`, `update.Run` writes:
  ```
  wt <version> was not installed via shll or Homebrew.
  Upgrade it however you installed it, or install the toolkit via https://shll.ai/install
  ```
  to `out` and returns `nil` (exit `0`) without invoking `shll` or `brew` — carrying no per-formula `brew install` line (conforming to `install-composition` Policy B).

### Standalone `/Cellar/` Homebrew fallback and brew-handling safety

When `detectInstallKind() == installBrew` and `shll` is absent from `PATH`, `runBrewFallback` preserves the Homebrew upgrade contract and brew-handling safety invariants:

- **`brew upgrade` is unbounded.** It runs via plain `exec.Command("brew", "upgrade", brewFormula)` inheriting `os.Stdin`/`os.Stdout`/`os.Stderr` so brew's tty-aware progress renders inline and Ctrl-C (`SIGINT`) remains the user's escape.
- **Bounded metadata calls terminate gracefully.** `brew update --quiet` (`brewUpdateTimeout = 5m`) and `brew info --json=v2 sahil87/tap/wt` (`brewInfoTimeout = 60s`) capture stdout while routing stderr to `os.Stderr`, and MUST be built via `newBoundedBrewCmd(ctx, args...)`, which sets `cmd.Cancel` to send `syscall.SIGTERM` and `cmd.WaitDelay = brewGraceDelay` (`10s`). No code path can immediately SIGKILL `brew` mid-transaction.
- **Brew-not-found detection:** when `skipBrewUpdate` is `false`, `brew update` maps `exec.ErrNotFound` → `ErrBrewNotFound`; when `true`, `brew info` inside `brewLatestVersion` performs the same mapping.

#### Scenario: a bounded brew call's context expiry delivers a trappable SIGTERM

- **GIVEN** a bounded brew subprocess built with `newBoundedBrewCmd` whose context expires
- **WHEN** the cancel fires
- **THEN** the process receives `SIGTERM` (trappable so brew can unwind), never an immediate `SIGKILL`
- **AND** a process that exits promptly after `SIGTERM` is never force-killed

### Release packaging — `checksums.txt`

- `.github/workflows/release.yml` generates `dist/checksums.txt` immediately after cross-compiling the four `wt-{os}-{arch}.tar.gz` archives via `(cd ../dist && LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt)` and attaches both `dist/*.tar.gz` and `dist/checksums.txt` in `softprops/action-gh-release`.
- Release CI publishes exclusively to GitHub Releases; `.github/workflows/release.yml` pushes no Homebrew tap formula (`sahil87/homebrew-tap` is a frozen read-only migration bridge).

## Internal API

- `update.Run(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer) error` — sole entry point called by `src/cmd/wt/update.go`.
- Exported errors: `ErrShllNotFound`, `ErrBrewNotFound`, `*DelegatedExitError{Code int}`.
- Test seams in `detectInstallKind()`: `WT_TEST_FORCE_SHLL=1` forces `installShll` and `WT_TEST_FORCE_BREW=1` forces `installBrew` (mirroring `WT_TEST_NO_LAUNCH=1` in `src/internal/worktree/apps.go`). Neither env var is set in production.

## Design Decisions

### Typed `*DelegatedExitError` + silent `wt.NewExitError` for `shll` exit-code passthrough
**Decision**: Return `*DelegatedExitError{Code int}` from `update.Run` when `shll update wt` exits non-zero, and translate it in `src/cmd/wt/update.go` via `return wt.NewExitError(delegatedErr.Code)`.
**Why**: Preserves `shll`'s exact exit code without printing a duplicate error after `shll` already streamed its stderr, matches `ErrBrewNotFound`/`ErrShllNotFound` handling, and avoids direct `os.Exit` calls inside Cobra `RunE` (keeping `wt serve --stdio` in-process dispatch safe).
**Rejected**: Returning raw `*exec.ExitError` to `main.go` (prints `"exit status N"` and collapses exit codes to `ExitGeneralError`); calling `wt.Exit` directly inside `RunE` (violates `TestExit_NoDirectSubcommandExit` and breaks `wt serve --stdio`).
*Introduced by*: `261216-59b8-delegate-update-shll-checksums`

### Env-var test seams paired with pure `classifyInstallPath`
**Decision**: Extract pure `classifyInstallPath(self, real, shllHome string)` for path-matching tests and pair `WT_TEST_FORCE_SHLL=1` with `WT_TEST_FORCE_BREW=1`; Homebrew fallback tests isolate `PATH` to a temp dir containing only the fake `brew` script (using POSIX sh builtins) so a host-installed `shll` binary cannot intercept fallback runs.
**Why**: Follows `wt`'s established env-var seam convention (`WT_TEST_FORCE_BREW=1`, `WT_TEST_NO_LAUNCH=1`) with zero subprocess-runner indirection while keeping both unit and compiled-binary tests deterministic.
**Rejected**: Injecting an `execCommand` interface/var across `internal/update` (inconsistent with the rest of `wt`); probing sibling `bin/shll` outside `PATH` (breaks `PATH`-stripped determinism and diverges from `install-composition`'s `exec.LookPath` rule).
*Introduced by*: `261216-59b8-delegate-update-shll-checksums`

### `skipBrewUpdate` is the leading parameter of `Run`
**Decision**: `Run(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer)` places the mode flag first and keeps the two `io.Writer` parameters adjacent at the tail.
**Why**: Preserves writer pairing and keeps the internal signature stable across callers (`src/cmd/wt/update.go`).
**Rejected**: Appending `skipBrewUpdate` after the writers (splits the writer pair and buries the mode flag).
*Introduced by*: `ipe5`

### `--skip-brew-update` visible contract flag; `--no-brew-update` visible alias
**Decision**: Both `--skip-brew-update` and `--no-brew-update` stay visible and non-deprecated on one bool; neither carries `MarkDeprecated`.
**Why**: The toolkit `update` standard freezes `--skip-brew-update` in `update --help` during the transition window, and keeping `--no-brew-update` visible preserves `wt`'s `--no-*` negation convention without warnings.
**Rejected**: Deprecating either flag via `MarkDeprecated` (prints per-run warnings or hides the flag from `--help`); dropping `--no-brew-update` (breaks documented `wt` flag surface).
*Introduced by*: `260719-32su-conform-update-version-shell-init`

### Graceful-bound helper for brew metadata calls; upgrade unbounded
**Decision**: Build every bounded brew call through `newBoundedBrewCmd` (`cmd.Cancel` = `SIGTERM`, `WaitDelay` = `10s`; `brew update` 5m, `brew info` 60s) and leave `brew upgrade` unbounded (`exec.Command`).
**Why**: Satisfies the toolkit `update` standard's brew-handling safety MUSTs — no `SIGKILL` mid-transaction and no short hard timeout on `brew upgrade` — structurally in one helper.
**Rejected**: Hard-bounding `brew upgrade` (risks corrupting kegs on slow GitHub API calls); per-call-site `cmd.Cancel` wiring (regression-prone).
*Introduced by*: `260719-32su-conform-update-version-shell-init`

## Cross-references

- Source: `src/internal/update/update.go` (`Run`, `delegateToShll`, `runBrewFallback`, `classifyInstallPath`, `detectInstallKind`, `isShllPath`, `brewLatestVersion`, `newBoundedBrewCmd`, `DelegatedExitError`, `ErrShllNotFound`, `ErrBrewNotFound`, `normalizeVersion`), `src/cmd/wt/update.go` (`updateCmd`), `.github/workflows/release.yml` (`checksums.txt` generation and release upload).
- Tests: `src/internal/update/update_test.go` (`TestClassifyInstallPath`, `TestRunNonBrewInstall`, `TestRunDelegatesToShll`, `TestRunBrewMigratesWhenShllPresent`, `TestRunSkipBrewUpdate`, `TestBrewBoundsAreGenerous`, `TestNewBoundedBrewCmd_GracefulSIGTERM`, `TestNormalizeVersion`), `src/cmd/wt/update_test.go` (`TestUpdate_NonBrewBranch`, `TestUpdate_DelegatesToShllAndPropagatesExitCode`, `TestUpdate_HelpContainsBothFlags`, `TestUpdate_SkipBrewUpdateFlagAccepted`, `TestUpdate_NoBrewUpdateFlagAccepted`, `TestUpdate_SkipBrewUpdateNoDeprecationWarning`).
- Sibling memory: [toolkit-standards-conformance](/wt-cli/toolkit-standards-conformance.md), [flag-naming-conventions](/wt-cli/flag-naming-conventions.md), [serve-stdio-contract](/wt-cli/serve-stdio-contract.md), [telemetry-ping-contract](/wt-cli/telemetry-ping-contract.md), [delete-dry-run-contract](/wt-cli/delete-dry-run-contract.md).
- Deletion candidates noted by review (`261216-59b8`): `isBrewInstalled` (`src/internal/update/update.go:307`) and `TestIsBrewInstalledReturnsBool` (`src/internal/update/update_test.go:394`) have zero production call sites after `detectInstallKind()`.
