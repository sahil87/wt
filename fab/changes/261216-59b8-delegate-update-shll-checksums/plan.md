# Plan: Delegate `wt update` to `shll` and Publish `checksums.txt`

**Change**: 261216-59b8-delegate-update-shll-checksums
**Intake**: `intake.md`

## Requirements

### wt-cli: `wt update` Delegation & Fallback

#### R1: Delegate managed installs (`shll` and Homebrew-with-`shll`) to `shll update wt`
`wt update` SHALL classify the running binary's install source using `os.Executable()` and `filepath.EvalSymlinks`. When the binary is shll-managed (either path contains `/shll/libexec/` or `/shll/bin/`, or sits under `$SHLL_HOME/libexec/` or `$SHLL_HOME/bin/` when `SHLL_HOME` is non-empty, or `WT_TEST_FORCE_SHLL=1` is set) OR Homebrew-installed (`/Cellar/` or `WT_TEST_FORCE_BREW=1`) AND `exec.LookPath("shll")` succeeds, `wt update` SHALL invoke `exec.CommandContext(ctx, shllPath, "update", "wt")` streaming `os.Stdin`, `out`, and `errOut` cleanly and MUST NOT invoke `brew`.

- **GIVEN** a shll-managed `wt` binary (`shll/libexec` or `shll/bin`) and `shll` on `PATH`
- **WHEN** the user runs `wt update`
- **THEN** `wt` executes `shll update wt` with stdio streamed directly and exits `0` on success

- **GIVEN** a Homebrew-installed `wt` binary (`/Cellar/`) and both `shll` and `brew` on `PATH`
- **WHEN** the user runs `wt update`
- **THEN** `wt` delegates to `shll update wt` (migrating off Homebrew) and does NOT invoke `brew`

#### R2: Exit-code passthrough and missing-`shll` error handling
When `shll update wt` exits with a non-zero status code (`*exec.ExitError`), `update.Run` SHALL return a typed `*DelegatedExitError` carrying that exit code, and `cmd/wt/update.go` SHALL exit with that exact exit code via `wt.Exit(code)` without printing a duplicate error message. When the binary is shll-managed and `exec.LookPath("shll")` fails, `update.Run` SHALL print a single diagnostic line (`wt update: shll not found on PATH.`) to `errOut` and return `ErrShllNotFound`, which `cmd/wt/update.go` SHALL map to `wt.Exit(wt.ExitGeneralError)`.

- **GIVEN** a shll-managed `wt` binary and a `shll` executable on `PATH` that writes an error to stderr and exits with code `3`
- **WHEN** the user runs `wt update`
- **THEN** `wt update` streams `shll`'s stderr, prints no extra `wt` error line, and exits with code `3`

- **GIVEN** a shll-managed `wt` binary and no `shll` executable on `PATH`
- **WHEN** the user runs `wt update`
- **THEN** `wt update` prints `wt update: shll not found on PATH.` to stderr (single line) and exits with `wt.ExitGeneralError` (`1`)

#### R3: Preserve `/Cellar/` Homebrew fallback when `shll` is absent
When the running binary is Homebrew-installed (`/Cellar/` or `WT_TEST_FORCE_BREW=1`) and `exec.LookPath("shll")` fails, `wt update` SHALL execute the existing Homebrew self-upgrade flow (`brew update --quiet` unless `skipBrewUpdate` is true, `brew info --json=v2 sahil87/tap/wt`, up-to-date short-circuit, and unbounded `brew upgrade sahil87/tap/wt`), preserving all existing brew-handling safety invariants (`newBoundedBrewCmd` with `SIGTERM` + 10s grace, generous 5m/60s timeouts, `ErrBrewNotFound`).

- **GIVEN** a Homebrew-installed `wt` binary (`/Cellar/`), `brew` on `PATH`, and no `shll` on `PATH`
- **WHEN** the user runs `wt update --skip-brew-update`
- **THEN** `brew update` is skipped while `brew info` and `brew upgrade` run normally

- **GIVEN** a Homebrew-installed `wt` binary (`/Cellar/`), `brew` on `PATH`, and no `shll` on `PATH`
- **WHEN** the user runs `wt update` (no flags)
- **THEN** `brew update --quiet`, `brew info`, and `brew upgrade` run in order with graceful SIGTERM bounds preserved

#### R4: Clean dev-build degradation and updated site documentation
When the running binary is neither shll-managed nor Homebrew-installed (e.g., `just local-install` in `~/.local/bin` or a `go build` dev binary), `wt update` SHALL print manual-update guidance to `out` stating it was not installed via shll or Homebrew (without per-formula `brew install` instructions, pointing to `https://hexokit.com`), MUST invoke neither `shll` nor `brew` (even if `shll` is on `PATH`), and SHALL exit `0`. User-facing `wt update` documentation in `docs/site/install.md` and `docs/site/workflows.md` SHALL reflect `shll` delegation and Homebrew fallback accurately.

- **GIVEN** a dev-built `wt` binary outside `shll/` and `/Cellar/`, with `shll` on `PATH`
- **WHEN** the user runs `wt update`
- **THEN** neither `shll` nor `brew` is executed, stdout reports `"was not installed via shll or Homebrew"` with a `https://hexokit.com` pointer, stderr is empty, and exit code is `0`

#### R5: Retain `--skip-brew-update` and `--no-brew-update` flags (prompt-free)
`wt update` SHALL keep both `--skip-brew-update` and `--no-brew-update` registered as visible, non-deprecated Cobra `BoolVar` flags bound to the same bool variable (`Args: cobra.NoArgs`), MUST NOT print a deprecation warning for either, and MUST run prompt-free in all environments. When delegating to `shll update wt`, both flags SHALL be accepted as no-ops (not forwarded to `shll`).

- **GIVEN** `wt update --help`
- **WHEN** inspected by `shll` or a user
- **THEN** both `--skip-brew-update` and `--no-brew-update` appear visibly in help output, and neither emits a deprecation warning when passed

- **GIVEN** a shll-managed `wt` binary with `shll` on `PATH`
- **WHEN** the user runs `wt update --skip-brew-update`
- **THEN** `wt` invokes `shll update wt` (without `--skip-brew-update` in `shll`'s argv) and exits `0`

### Release Packaging: `checksums.txt`

#### R6: Generate and attach `checksums.txt` in `.github/workflows/release.yml`
`.github/workflows/release.yml` SHALL generate `dist/checksums.txt` covering all four platform `wt-*.tar.gz` tarballs using `LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt` and attach `dist/checksums.txt` alongside `dist/*.tar.gz` in the `softprops/action-gh-release` step, while keeping the existing Homebrew tap update step intact.

- **GIVEN** a `v*` tag push or manual `workflow_dispatch` release run
- **WHEN** the cross-compile and release steps run
- **THEN** `dist/checksums.txt` is generated with deterministic C-locale SHA256 lines for all 4 `wt-{os}-{arch}.tar.gz` archives and uploaded to the GitHub Release alongside `dist/*.tar.gz`

### Design Decisions

#### Typed `*DelegatedExitError` for `shll` exit-code passthrough
**Decision**: Return a typed `*DelegatedExitError{Code int}` from `update.Run` when `shll update wt` exits non-zero, and handle it in `src/cmd/wt/update.go` via `wt.Exit(delegatedErr.Code)`.
**Why**: Preserves `shll`'s exact exit code per `shll standards update` and Plan U3 while preventing `main.go` from printing a redundant error line after `shll` already streamed its own stderr — matching the existing `ErrBrewNotFound` → `wt.Exit` pattern and ensuring `beforeExit` hooks run cleanly.
**Rejected**: Returning raw `*exec.ExitError` to `main.go` (would print `"exit status N"` to stderr and collapse all exit codes to `wt.ExitGeneralError`); calling `os.Exit` directly inside `internal/update` (violates Constitution Principle V and bypasses `wt.BeforeExit`).
*Introduced by*: 261216-59b8-delegate-update-shll-checksums

#### Env-var test seam `WT_TEST_FORCE_SHLL=1` paired with pure path classifier
**Decision**: Extract pure `classifyInstallPath(self, real, shllHome string)` for path-matching tests and add `WT_TEST_FORCE_SHLL=1` alongside `WT_TEST_FORCE_BREW=1`, isolating `PATH` in Homebrew-fallback tests so the host's `shll` binary cannot hijack fallback runs.
**Why**: Matches the codebase's established env-var seam convention (`WT_TEST_FORCE_BREW=1`, `WT_TEST_NO_LAUNCH=1`) without introducing subprocess-runner interfaces or global function-pointer indirection, while still giving 100% deterministic unit and binary-level test coverage.
**Rejected**: Refactoring `internal/update` around an injected `execCommand` runner interface (unnecessary indirection inconsistent with the rest of `wt`); probing sibling `bin/shll` outside `PATH` (would make `PATH`-stripped tests non-deterministic and diverge from `shll standards install-composition`'s `exec.LookPath` rule).
*Introduced by*: 261216-59b8-delegate-update-shll-checksums

## Tasks

### Phase 1: Core Implementation

- [x] T001 Implement install-source classification (`classifyInstallPath`, `WT_TEST_FORCE_SHLL=1`), `shll update wt` delegation (`delegateToShll`, `DelegatedExitError`, `ErrShllNotFound`), preserved `/Cellar/` Homebrew fallback, and updated dev-build guidance in `src/internal/update/update.go` <!-- R1, R2, R3, R4 -->
- [x] T002 Update `src/cmd/wt/update.go` (`Short`, `--skip-brew-update` help copy, `DelegatedExitError` exit-code passthrough, `ErrShllNotFound` exit mapping) <!-- R1, R2, R5 -->

### Phase 2: Verification & Release Packaging

- [x] T003 Add and update unit and CLI integration tests in `src/internal/update/update_test.go` and `src/cmd/wt/update_test.go` covering shll delegation, exit-code passthrough, missing `shll`, Homebrew migration vs. fallback (isolated `PATH`), `--skip-brew-update` no-op under delegation, path classification, and updated dev-build output <!-- R1, R2, R3, R4, R5 -->
- [x] T004 [P] Generate `dist/checksums.txt` (`LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt`) and attach it in `softprops/action-gh-release` in `.github/workflows/release.yml` <!-- R6 -->
- [x] T005 [P] Update `wt update` descriptions in `docs/site/install.md` and `docs/site/workflows.md` to reflect `shll` delegation and Homebrew fallback without per-formula `brew install` instructions <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/update/update.go` delegates to `shll update wt` (streaming stdio, never invoking `brew`) when binary is shll-managed (`shll/libexec`, `shll/bin`, or `$SHLL_HOME/{libexec,bin}`) or Homebrew-installed (`/Cellar/`) and `shll` is on `PATH`
- [x] A-002 R2: `DelegatedExitError` propagates `shll`'s exact non-zero exit code via `wt.Exit` with no duplicate stderr line, and shll-managed binaries without `shll` on `PATH` emit a single `wt update: shll not found on PATH.` line and exit `wt.ExitGeneralError` *(verified: `src/cmd/wt/update.go` returns `wt.NewExitError(code)` per `TestExit_NoDirectSubcommandExit`, which exits with exact code and no duplicate stderr via `main.go:mapRootError`)*
- [x] A-003 R3: Homebrew-installed binaries (`/Cellar/`) without `shll` on `PATH` run the existing Homebrew fallback with `newBoundedBrewCmd` (SIGTERM + 10s grace), generous 5m/60s timeouts, unbounded `brew upgrade`, and `ErrBrewNotFound` intact
- [x] A-004 R4: Dev/non-managed binaries print `"was not installed via shll or Homebrew"` with a `https://hexokit.com` pointer (no `brew install sahil87/tap/wt`), invoke neither `shll` nor `brew`, exit `0`, and `docs/site/install.md` + `docs/site/workflows.md` match
- [x] A-005 R5: `wt update --help` retains both `--skip-brew-update` and `--no-brew-update` visibly without deprecation warnings; both are accepted as no-ops when delegating to `shll` and honor skip-refresh in Homebrew fallback
- [x] A-006 R6: `.github/workflows/release.yml` generates `dist/checksums.txt` via `LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt` and attaches `dist/checksums.txt` alongside `dist/*.tar.gz` in `softprops/action-gh-release` while keeping the Homebrew tap update step intact

### Scenario Coverage

- [x] A-007 R1: Unit and CLI integration tests pass (`go test ./...`) covering shll delegation, Homebrew-with-`shll` migration, Homebrew-without-`shll` fallback, path classification, and `--skip-brew-update` no-op under delegation
- [x] A-008 R2: Unit and CLI integration tests verify non-zero exit-code passthrough from fake `shll` and `ErrShllNotFound` handling when `shll` is absent

### Edge Cases & Error Handling

- [x] A-009 R3: Homebrew fallback tests isolate `PATH` so a host-installed `shll` binary never intercepts fallback tests, and `TestNewBoundedBrewCmd_GracefulSIGTERM` and `TestBrewBoundsAreGenerous` remain green
- [x] A-010 R4: Dev-build tests verify neither `shll` nor `brew` is invoked even when a fake `shll` exists on `PATH`

### Code Quality

- [x] A-011 Pattern consistency: Changes follow `wt` naming, thin-`cmd/` boundary (Constitution Principle V), `wt.Exit` error mapping (Principle III), and env-var test seam conventions
- [x] A-012 No unnecessary duplication: Existing brew helpers (`newBoundedBrewCmd`, `brewLatestVersion`, `normalizeVersion`) are reused without duplication and functions stay focused (<50 lines where practical)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/update/update.go:307` (`isBrewInstalled`) — `Run` now dispatches via `detectInstallKind()` directly, leaving `isBrewInstalled()` with zero production call sites (referenced only by the legacy smoke test `TestIsBrewInstalledReturnsBool`).
- `src/internal/update/update_test.go:394` (`TestIsBrewInstalledReturnsBool`) — smoke test covering only the now-redundant `isBrewInstalled()` wrapper, superseded by `TestClassifyInstallPath` and `TestRunNonBrewInstall`.

## Deferred Findings

- should-fix — `docs/site/workflows.md:253` — "See also" bullet still describes `./install.md` as `Homebrew, manual install, and the shell wrapper` even though `docs/site/install.md` now documents direct `shll.ai` installation.
- scope — `docs/site/skill.md:57` — `wt update` summary (and synced `src/cmd/wt/skill.md:57`) still says `self-update the binary via Homebrew` rather than delegating to `shll update wt` (with Homebrew fallback).
- scope — `README.md:19` — Install paragraph still says `Installs wt (plus the shll meta-CLI) via Homebrew, handling tap trust automatically.` instead of direct GitHub Release installation into `~/.local/share/shll/`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Keep `update.Run(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer) error` signature unchanged and use `context.Background()` inside `delegateToShll` | Matches existing `update.Run` convention (which already creates contexts internally for brew calls) and avoids unnecessary churn across the single caller in `cmd/wt/update.go` | S:90 R:95 A:95 D:95 |
| 2 | Certain | Pass `os.Stdin`, `out`, and `errOut` to `exec.CommandContext(ctx, shllPath, "update", "wt")` | Cobra's `cmd.OutOrStdout()` / `cmd.ErrOrStderr()` are `os.Stdout` / `os.Stderr` (`*os.File`) in production so TTY fd inheritance works directly, while unit tests capture output cleanly via `bytes.Buffer` | S:90 R:95 A:95 D:90 |

2 assumptions (2 certain, 0 confident, 0 tentative).
