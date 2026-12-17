# Plan: Drop Homebrew Tap CI from Release Workflow

**Change**: 261217-u5tg-drop-homebrew-tap-ci
**Intake**: `intake.md`

## Requirements

### Release CI: Retire Homebrew Tap Push

#### R1: Release workflow publishes only to GitHub Releases with `checksums.txt`
`.github/workflows/release.yml` SHALL NOT contain the `Update Homebrew tap` step or reference `HOMEBREW_TAP_TOKEN`, `sahil87/homebrew-tap`, or `.github/formula-template.rb`. It MUST preserve all preceding steps — checkout, manual-dispatch tag creation, Go setup, version extraction, 4-platform cross-compilation (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`), `dist/checksums.txt` generation (`LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt`), release-notes base-tag calculation, and `softprops/action-gh-release` upload of `dist/*.tar.gz` and `dist/checksums.txt`.

- **GIVEN** a tag push `v*` or `workflow_dispatch` on `main` triggers `.github/workflows/release.yml`
- **WHEN** the `release` job runs to completion
- **THEN** the workflow cross-compiles all four platform tarballs, computes `dist/checksums.txt`, and publishes a GitHub Release with `dist/*.tar.gz` and `dist/checksums.txt` attached
- **AND** no step clones, renders formulas for, or pushes to `sahil87/homebrew-tap`

#### R2: Remove `.github/formula-template.rb`
`.github/formula-template.rb` SHALL be deleted from the repository, and no active workflow, script, recipe, or Go test SHALL reference it.

- **GIVEN** the repository working tree after apply
- **WHEN** checking `.github/` and running `just test`
- **THEN** `.github/formula-template.rb` does not exist
- **AND** all Go unit, integration, and skill-drift tests pass cleanly

### Release Tooling & Documentation: Align with Direct GitHub Releases

#### R3: Release script and `justfile` reflect GitHub-Release-only CI
`scripts/release.sh` (header comment and completion message) and `justfile` (`release` recipe comment) SHALL describe CI as cross-compiling and creating the GitHub Release without claiming that CI updates the Homebrew tap.

- **GIVEN** a maintainer runs `scripts/release.sh` or reads `justfile`
- **WHEN** inspecting the comments and final status message
- **THEN** neither file claims that CI updates a Homebrew tap formula

#### R4: `README.md` and `docs/specs/` reflect retired tap CI and direct GitHub Releases install
`README.md` (`## Install`), `docs/specs/build-and-release.md`, and `docs/specs/index.md` SHALL remove stale claims of Homebrew-based installation or automated Homebrew tap CI updates (including `HOMEBREW_TAP_TOKEN` / `Formula/wt.rb` pre-release setup and `brew install sahil87/tap/wt`), while keeping `README.md` conformant with the toolkit `install-composition` standard (Policy B: `https://shll.ai/install` curl bootstrap, no per-formula `brew install` line).

- **GIVEN** a user or maintainer reads `README.md`, `docs/specs/build-and-release.md`, or `docs/specs/index.md`
- **WHEN** checking install and release documentation
- **THEN** `README.md` describes `curl -fsSL https://shll.ai/install | sh -s -- wt` as installing directly from GitHub Releases into `~/.local/share/shll/`
- **AND** `docs/specs/build-and-release.md` and `docs/specs/index.md` describe GitHub Release publishing (including `checksums.txt`) with no Homebrew tap CI step or `HOMEBREW_TAP_TOKEN` prerequisite

### Non-Goals

- Modifying `src/cmd/wt/update.go`, `src/internal/update/update.go`, or their tests — runtime `wt update` delegation and the standalone `/Cellar/` Homebrew fallback remain intact for legacy Homebrew installs.
- Modifying `docs/site/install.md` (already describes direct GitHub Releases) or `docs/site/workflows.md` (documents the preserved runtime `wt update` fallback).
- Deleting the `HOMEBREW_TAP_TOKEN` repository secret on GitHub — post-Wave-2 operator housekeeping after all 8 repos merge.

### Deprecated Requirements

#### Automated Homebrew tap update in release CI
**Reason**: `shll v0.3.10+` installs and upgrades directly from GitHub Releases using `checksums.txt`, and `sahil87/homebrew-tap` is permanently frozen at `shll 0.3.12` + `hexokit 3.44.0` as a read-only migration bridge.
**Migration**: Releases publish `wt-{os}-{arch}.tar.gz` and `checksums.txt` to GitHub Releases; `https://shll.ai/versions.json` tracks releases via the GitHub Releases API.

## Tasks

### Phase 1: Core Implementation

- [x] T001 Remove the `Update Homebrew tap` step from `.github/workflows/release.yml` while preserving all preceding cross-compile, `checksums.txt`, and GitHub Release steps <!-- R1 -->
- [x] T002 [P] Delete `.github/formula-template.rb` <!-- R2 -->
- [x] T003 [P] Remove Homebrew tap update claims from `scripts/release.sh` and `justfile` <!-- R3 -->
- [x] T004 [P] Update `README.md`, `docs/specs/build-and-release.md`, and `docs/specs/index.md` to remove stale Homebrew tap/install references and document GitHub Release + `checksums.txt` publishing <!-- R4 -->

### Phase 2: Verification

- [x] T005 Validate `.github/workflows/release.yml` syntax, confirm zero remaining references to `.github/formula-template.rb` or `HOMEBREW_TAP_TOKEN` in active repo files, and run `just test` <!-- R1 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `.github/workflows/release.yml` contains no `Update Homebrew tap` step and no reference to `HOMEBREW_TAP_TOKEN`, `homebrew-tap`, or `formula-template.rb`, while preserving cross-compilation for all 4 platforms, `dist/checksums.txt` generation, and `softprops/action-gh-release` upload of `dist/*.tar.gz` and `dist/checksums.txt`
- [x] A-002 R2: `.github/formula-template.rb` is deleted from the repository
- [x] A-003 R3: `scripts/release.sh` and `justfile` no longer mention updating the Homebrew tap
- [x] A-004 R4: `README.md` line 18 describes direct installation from GitHub Releases into `~/.local/share/shll/` (conformant with `install-composition` Policy B), and `docs/specs/build-and-release.md` + `docs/specs/index.md` describe GitHub-Release-only publishing with `checksums.txt` and no Homebrew tap CI step or `HOMEBREW_TAP_TOKEN` pre-release setup

### Behavioral Correctness

- [x] A-005 R1: `.github/workflows/release.yml` parses as valid YAML and retains `steps.version.outputs.tag`, `Cross-compile` (`wt-{os}-{arch}.tar.gz` + `checksums.txt`), `Determine release notes base tag`, and `Create GitHub Release`
- [x] A-006 R2: `just test` (`cd src && go test ./...`, with `WT_WRAPPER` unset if inherited from the host shell) passes with zero failures, and `src/cmd/wt/update.go` + `src/internal/update/update.go` remain untouched

### Removal Verification

- [x] A-007 R1: Searching active files (excluding `fab/changes/`, `fab/plans/`, and `docs/memory/` which is updated during hydrate) finds zero references to `HOMEBREW_TAP_TOKEN`, `formula-template.rb`, or `Formula/wt.rb`

### Scenario Coverage

- [x] A-008 R3: `scripts/release.sh --help` exits 0 and `scripts/release.sh` passes `bash -n` syntax check

### Code Quality

- [x] A-009 Pattern consistency: Edits match existing prose, shell comment, YAML indentation, and Markdown formatting across touched files
- [x] A-010 No unnecessary duplication: Changes reuse existing conventions (`docs/site/install.md` wording for `README.md`) with minimal, focused diffs

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Remove `Update Homebrew tap` step from `.github/workflows/release.yml` and delete `.github/formula-template.rb` | Locked by plan T3 and intake § What Changes | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep `dist/checksums.txt` generation and release attachment intact in `.github/workflows/release.yml` | Required by `wt-cli/update-command-contract` and `shll` direct installer | S:90 R:90 A:95 D:95 |
| 3 | Certain | Update `scripts/release.sh`, `justfile`, `README.md`, `docs/specs/build-and-release.md`, and `docs/specs/index.md` | Aligns all active release tooling, README, and specs with retired tap CI and `install-composition` Policy B | S:85 R:95 A:90 D:90 |
| 4 | Certain | Preserve runtime `wt update` Homebrew fallback and `--skip-brew-update` / `--no-brew-update` flags untouched | Governed by `wt-cli/update-command-contract` and toolkit `update` standard; outside T3 scope | S:90 R:90 A:95 D:90 |

4 assumptions (4 certain, 0 confident, 0 tentative).
