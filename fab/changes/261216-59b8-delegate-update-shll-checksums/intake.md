# Intake: Delegate `wt update` to `shll` and Publish `checksums.txt`

**Change**: 261216-59b8-delegate-update-shll-checksums
**Created**: 2026-12-16

## Origin

> Execute step U3 (Flip wt update to delegate up to shll update wt + upload checksums.txt in .github/workflows/release.yml) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-16-fast-host-link-and-direct-install.md. Read the whole plan first (Decisions and Rules bind you), then implement only the U3 Brief.

Initiated as a one-shot `/fab-new` executing Step **U3** of the cross-repo plan *Fast Host Linking, Direct Binary Installs & `tmux >= 3.8`* (`26-12-16-fast-host-link-and-direct-install.md`). All design decisions in the plan's *Decisions Already Taken* table, the *U1–U6* step specification, and the updated toolkit standard (`shll standards update` and `shll standards install-composition`) bind this change and are not reopened.

## Why

The HexoKit toolkit (`shll` Option 2, Step `S1`/`RS1`) has moved from Homebrew as the primary install/update backend to direct SHA256-verified GitHub Release downloads managed by `shll` under `${XDG_DATA_HOME:-$HOME/.local/share}/shll/` (`libexec/<tool>/<version>/` + atomic `bin/` symlinks).

Today, `wt` still assumes Homebrew is the only managed install path:

1. **`wt update` fails to upgrade shll-managed installs.** `src/internal/update/update.go` only recognizes binaries resolving under `/Cellar/` (`isBrewInstalled()`). A `wt` binary installed by `shll` into `shll/libexec/wt/<ver>/wt` (symlinked from `shll/bin/wt`) hits the non-brew short-circuit and prints `"was not installed via Homebrew"` with a stale `brew install sahil87/tap/wt` suggestion instead of upgrading.
2. **Legacy Homebrew installs do not migrate when `wt update` is run directly.** Users who already have `shll` installed and run `wt update` on a `/Cellar/` binary remain on Homebrew instead of delegating to `shll update wt` (which installs directly into `shll/bin` and cleans up legacy tap kegs).
3. **GitHub Releases lack `checksums.txt`.** `.github/workflows/release.yml` uploads the four `dist/wt-{os}-{arch}.tar.gz` tarballs without a `checksums.txt` asset. When `shll` falls back from the GitHub Releases API to `versions.json` (e.g., on API rate limits), it verifies downloads fail-closed against `checksums.txt` — missing digests abort direct installs and updates.

Flipping `wt update` to delegate up to `shll update wt` (keeping the `/Cellar/` Homebrew fallback only when `shll` is absent) and publishing `checksums.txt` in `.github/workflows/release.yml` brings `wt` into conformance with the toolkit `update` standard without duplicating download, verification, or symlink-swap logic in `wt`.

## What Changes

### 1. Install-source classification & `shll update wt` delegation (`src/internal/update/update.go`)

Replace the single Homebrew-only check with an explicit install-source dispatch that follows the plan's U3 brief and `shll standards update`:

- **Path detection helpers:**
  - Resolve the running binary path via `os.Executable()` and `filepath.EvalSymlinks(self)` (normalizing separators via `filepath.ToSlash` on both `self` and `real`).
  - `isShllManaged()` returns `true` when:
    - `os.Getenv("WT_TEST_FORCE_SHLL") == "1"` (test seam mirroring `WT_TEST_FORCE_BREW=1` and `WT_TEST_NO_LAUNCH=1`), OR
    - `self` or `real` contains `"/shll/libexec/"` or `"/shll/bin/"`, OR
    - `SHLL_HOME` is non-empty and `self` or `real` sits under `<SHLL_HOME>/libexec/` or `<SHLL_HOME>/bin/`.
  - `isBrewInstalled()` preserves the existing `/Cellar/` check and `WT_TEST_FORCE_BREW=1` test seam.
- **Dispatch decision matrix inside `update.Run(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer) error`:**

| Binary install source | `exec.LookPath("shll")` | Behavior |
|---|---|---|
| shll-managed (`shll/libexec` or `shll/bin`) | Found (`shllPath`) | Delegate up to `shll update wt` |
| shll-managed (`shll/libexec` or `shll/bin`) | Not found | Print single diagnostic `wt update: shll not found on PATH.` to `errOut` and return `ErrShllNotFound` (mapped to `wt.ExitGeneralError` in `cmd/wt/update.go`) |
| Homebrew (`/Cellar/`) | Found (`shllPath`) | Delegate up to `shll update wt` (migrates install off Homebrew to `shll`) |
| Homebrew (`/Cellar/`) | Not found | Execute the existing `/Cellar/` Homebrew fallback (`brew update --quiet` unless `skipBrewUpdate`, `brew info --json=v2 sahil87/tap/wt`, `brew upgrade sahil87/tap/wt`) with all existing brew-handling safety invariants intact (`newBoundedBrewCmd`, SIGTERM + 10s grace, unbounded `brew upgrade`, `ErrBrewNotFound`) |
| Neither (dev build / `~/.local/bin` / hand-placed) | Either | Print manual-update guidance to `out` and return `nil` (exit `0`), invoking neither `shll` nor `brew` |

- **Delegation mechanics (`delegateToShll`):**
  - Build `cmd := exec.CommandContext(context.Background(), shllPath, "update", "wt")`.
  - Wire streams cleanly: `cmd.Stdin = os.Stdin`, `cmd.Stdout = out`, `cmd.Stderr = errOut`. (In production Cobra passes `os.Stdout`/`os.Stderr`, which are `*os.File` so `os/exec` passes the fds directly preserving TTY output; in unit tests passing `bytes.Buffer` captures output cleanly.)
  - `--skip-brew-update` / `--no-brew-update` are accepted as no-ops on the delegation path (NOT forwarded to `shll update wt`).
  - **Exit code passthrough:** if `cmd.Run()` returns an `*exec.ExitError`, return a typed `*DelegatedExitError{Code: exitErr.ExitCode()}` sentinel/type so `cmd/wt/update.go` calls `wt.Exit(delegatedErr.Code)` directly without double-printing stderr (since `shll` already streamed its own diagnostics). If `cmd.Run()` fails to start (non-`*exec.ExitError`), return a wrapped error (`fmt.Errorf("shll update failed: %w", err)`).
- **Updated non-managed / dev-build message:**
  - Replace the Homebrew-only message (`wt <version> was not installed via Homebrew.` + `brew install sahil87/tap/wt`) with toolkit-standard-compliant copy that drops the per-formula `brew install` line (Policy B):
    ```
    wt <version> was not installed via shll or Homebrew.
    Upgrade it however you installed it, or install the toolkit via https://hexokit.com
    ```
- **Prompt-free invariant:** `wt update` remains strictly prompt-free in all environments (TTY or non-TTY) across all branches.

### 2. Cobra command wiring & flag surface (`src/cmd/wt/update.go`)

- Update `Short` from `"Self-update the wt binary via Homebrew"` to `"Self-update the wt binary"`.
- Retain **both** visible, non-deprecated flags bound to the same `skipBrewUpdate` bool (`Args: cobra.NoArgs` unchanged):
  - `--skip-brew-update`: `"skip internal brew update tap-metadata refresh (Homebrew fallback only; no-op when delegating to shll)"`
  - `--no-brew-update`: `"alias for --skip-brew-update"`
- In `RunE`, handle the typed outcomes before returning to `main.go`:
  - `var delegatedErr *update.DelegatedExitError; if errors.As(err, &delegatedErr) { wt.Exit(delegatedErr.Code) }`
  - `if errors.Is(err, update.ErrBrewNotFound) || errors.Is(err, update.ErrShllNotFound) { wt.Exit(wt.ExitGeneralError) }`
  - Any other non-nil error returns normally to `main.go` (`wt.ExitGeneralError`).

### 3. Release workflow `checksums.txt` (`.github/workflows/release.yml`)

- Immediately after the `Cross-compile` loop builds all four `dist/wt-{os}-{arch}.tar.gz` tarballs, generate `dist/checksums.txt` using deterministic C-locale ordering (per `shll standards update`):
  ```bash
  (cd ../dist && LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt)
  ```
  (Note: `Cross-compile` uses `working-directory: src`, so `../dist` is the repo-root `dist/` directory; alternatively add a dedicated `Generate checksums` step at repo root running `(cd dist && LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt)`.)
- Attach `dist/checksums.txt` alongside `dist/*.tar.gz` in `softprops/action-gh-release`:
  ```yaml
  files: |
    dist/*.tar.gz
    dist/checksums.txt
  ```
- Keep the existing `Update Homebrew tap` step intact for transition compatibility.

### 4. Tests & user-facing docs

- **Unit tests (`src/internal/update/update_test.go`):**
  - Delegation when shll-managed (`WT_TEST_FORCE_SHLL=1`) and fake `shll` is on `PATH`: asserts `shll` is invoked with exact args `update wt`, stdio streams through, and exit code 0 succeeds.
  - Delegation when shll-managed and fake `shll` exits non-zero (e.g. exit 42): asserts `*DelegatedExitError` carries `Code == 42`.
  - Delegation when shll-managed and `shll` is NOT on `PATH`: asserts single diagnostic line on `errOut` and `errors.Is(err, ErrShllNotFound)`.
  - Migration delegation when Homebrew-installed (`WT_TEST_FORCE_BREW=1`) AND fake `shll` IS on `PATH`: asserts `shll update wt` runs and `brew` is NOT invoked (even when fake `brew` is also on `PATH`).
  - Homebrew fallback when Homebrew-installed (`WT_TEST_FORCE_BREW=1`) and `shll` is NOT on `PATH` (isolated `PATH` containing only fake `brew`, so the host's real `shll` cannot interfere): preserves all `TestRunSkipBrewUpdate` assertions (`skip=true` omits `brew update` and runs `info`+`upgrade`; `skip=false` runs `brew update`).
  - `--skip-brew-update` no-op under `shll` delegation: `Run(true, ...)` invokes `shll update wt` without passing `--skip-brew-update` to `shll`.
  - Dev-build / non-managed path (`TestRunNonBrewInstall` updated): invokes neither `shll` nor `brew` (even if fake `shll` is on `PATH`), prints updated `"was not installed via shll or Homebrew"` guidance, exits `nil`.
  - Path helper unit tests covering `/shll/libexec/`, `/shll/bin/`, `SHLL_HOME`, `/Cellar/`, and non-managed paths (pure helper `classifyInstallPath(self, real, shllHome string)`).
  - Existing brew-handling safety tests (`TestBrewBoundsAreGenerous`, `TestNewBoundedBrewCmd_GracefulSIGTERM`) preserved untouched.
- **CLI integration tests (`src/cmd/wt/update_test.go`):**
  - Update existing dev-build tests (`TestUpdate_NonBrewBranch`, `TestUpdate_SkipBrewUpdateFlagAccepted`, `TestUpdate_NoBrewUpdateFlagAccepted`) for the updated guidance text.
  - Retain `TestUpdate_HelpContainsBothFlags`, `TestUpdate_SkipBrewUpdateNoDeprecationWarning`, `TestUpdate_RejectsArgs`, and `TestUpdate_AppearsInHelp`.
  - Add end-to-end binary tests via `runWt` with `WT_TEST_FORCE_SHLL=1` + fake `shll` on `PATH` verifying stdout/stderr streaming and non-zero exit code passthrough (e.g., exit code `3` from fake `shll` becomes `r.ExitCode == 3` with no duplicate error line from `wt`).
- **Site docs (`docs/site/install.md`, `docs/site/workflows.md`):**
  - Update `wt update` descriptions to reflect `shll update wt` delegation with Homebrew fallback and remove the stale `brew install sahil87/tap/wt` wording in `wt update`'s manual-install note.

## Affected Memory

- `wt-cli/update-command-contract`: (modify) Document flipped `wt update` → `shll update wt` delegation (for `shll/libexec`, `shll/bin`, and `/Cellar/`-with-`shll`), `/Cellar/` Homebrew fallback when `shll` is absent, `DelegatedExitError` exit-code passthrough, `ErrShllNotFound`, `WT_TEST_FORCE_SHLL` seam, updated dev-build guidance, and `--skip-brew-update` no-op behavior under delegation.
- `wt-cli/toolkit-standards-conformance`: (modify) Update `update` standard conformance entry to reflect Option 2 `shll update wt` delegation and `checksums.txt` release asset, and Policy B cleanup of the non-managed reinstall hint.
- `wt-cli/delete-dry-run-contract`: (modify) Update the destructive-path audit row for `wt update` (delegated to `shll`, with Homebrew fallback).

## Impact

- **Go source**: `src/internal/update/update.go`, `src/internal/update/update_test.go`, `src/cmd/wt/update.go`, `src/cmd/wt/update_test.go`.
- **CI / Release**: `.github/workflows/release.yml` (adds `dist/checksums.txt` generation and release attachment).
- **Documentation**: `docs/site/install.md`, `docs/site/workflows.md`; memory files above during hydrate; `docs/specs/cli-surface.md` and `docs/specs/build-and-release.md` can be synced via `/docs-hydrate-specs` if desired.
- **Constitution compliance**: Principle I (no hidden state; `shll` remains optional — probed via `exec.LookPath`, Homebrew fallback preserved when absent, dev build degrades cleanly), Principle II (Cobra command surface, `SilenceUsage`/`SilenceErrors`, long-form flags), Principle III (typed exit codes via `wt.Exit`), Principle IV (unit + binary integration tests), Principle V (logic in `src/internal/update`, thin `src/cmd/wt/update.go`), and Toolkit Standards (`update` + `install-composition`).
- **Telemetry**: `wt update` remains classified as housekeeping by `src/cmd/wt/telemetry.go` — no change to telemetry behavior.

## Open Questions

None — all requirements and design choices are pinned by Step U3 of `26-12-16-fast-host-link-and-direct-install.md`, `shll standards update`, `shll standards install-composition`, and the existing `wt` constitution and update contract.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Delegate `wt update` up to `shll update wt` for both shll-managed (`shll/libexec`, `shll/bin`) and `/Cellar/` Homebrew installs when `shll` is on `PATH`, falling back to Homebrew only when `shll` is absent under `/Cellar/` | Explicitly mandated by plan `26-12-16-fast-host-link-and-direct-install.md` (Step U3) and `shll standards update` | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep `--skip-brew-update` and `--no-brew-update` visible and non-deprecated on `wt update`, treating them as no-ops when delegating to `shll` and honoring them in the `/Cellar/` Homebrew fallback | Plan U3 + `shll standards update` require `--skip-brew-update` compatibility; existing `wt-cli/update-command-contract.md` and `wt-cli/flag-naming-conventions.md` retain `--no-brew-update` as a visible alias | S:95 R:95 A:95 D:95 |
| 3 | Certain | Generate `dist/checksums.txt` via `LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt` and attach it in `softprops/action-gh-release` alongside `dist/*.tar.gz`, keeping the Homebrew tap update step intact | Explicitly mandated by plan Step U3 and `shll standards update` ("Release artifacts & `checksums.txt`") | S:95 R:95 A:95 D:95 |
| 4 | Certain | Propagate `shll update wt`'s non-zero exit code verbatim via a typed `*DelegatedExitError` and `wt.Exit(code)` without double-printing stderr | Plan U3 specifies streaming stdio cleanly and returning `shll`'s exit code; matches `cmd/wt/update.go`'s existing `wt.Exit` pattern for avoiding duplicate cobra error lines | S:90 R:90 A:90 D:90 |
| 5 | Certain | Detect shll-managed installs via `/shll/libexec/` or `/shll/bin/` (plus `SHLL_HOME` prefix when set) on either `os.Executable()` or its `filepath.EvalSymlinks` target, with a `WT_TEST_FORCE_SHLL=1` test seam mirroring `WT_TEST_FORCE_BREW=1` | Matches `shll`'s `libexec/<tool>/<ver>` + `bin/<cmd>` layout (`shll standards install-composition`) and follows `wt`'s established env-var test seam convention (`WT_TEST_FORCE_BREW=1`, `WT_TEST_NO_LAUNCH=1`) | S:85 R:85 A:85 D:80 |
| 6 | Certain | When the binary is shll-managed (`shll/libexec` or `shll/bin`) but `shll` is not found via `exec.LookPath("shll")`, emit a single stderr diagnostic (`wt update: shll not found on PATH.`) and exit `wt.ExitGeneralError` via `ErrShllNotFound` | Avoids misclassifying a shll-managed install as a dev build, stays consistent with `ErrBrewNotFound`, and keeps `exec.LookPath` deterministic in tests | S:75 R:90 A:80 D:75 |
| 7 | Certain | Replace the dev-build reinstall hint (`brew install sahil87/tap/wt`) with `"wt <version> was not installed via shll or Homebrew.\nUpgrade it however you installed it, or install the toolkit via https://hexokit.com"` and update `docs/site/` `wt update` notes accordingly | Conforms to `shll standards update` ("not installed via shll or Homebrew") and `shll standards install-composition` Policy B (no per-formula `brew install` instructions) | S:80 R:95 A:85 D:80 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
