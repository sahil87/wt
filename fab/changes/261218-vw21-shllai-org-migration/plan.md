# Plan: Migrate `wt` to `shllai` GitHub Org and `shll.ai/install`

**Change**: 261218-vw21-shllai-org-migration
**Intake**: `intake.md`

## Requirements

### wt-cli: Update Command Guidance URL

#### R1: Point non-managed `wt update` guidance to `https://shll.ai/install`
`src/internal/update/update.go` MUST set `toolkitURL = "https://shll.ai/install"` so that non-managed / dev-build runs (`installNone`) emit `https://shll.ai/install` instead of `https://hexokit.com`. `brewFormula = "sahil87/tap/wt"` MUST remain unchanged for the legacy `/Cellar/` Homebrew fallback. `src/internal/update/update_test.go` (`TestRunNonBrewInstall`) MUST verify the updated URL and keep the negative check against per-formula `brew install sahil87/tap/wt` guidance.

- **GIVEN** a `wt` binary classified as `installNone` (neither shll-managed nor under `/Cellar/`)
- **WHEN** `update.Run(false, "v0.0.3", &stdout, &stderr)` executes
- **THEN** `stdout` contains `"v0.0.3 was not installed via shll or Homebrew"` and `"https://shll.ai/install"`
- **AND** `stdout` does not contain `"https://hexokit.com"` or `"brew install sahil87/tap/wt"`
- **AND** `stderr` is empty and the return error is `nil`

- **GIVEN** a `/Cellar/` Homebrew binary with `shll` absent from `PATH`
- **WHEN** `runBrewFallback` runs
- **THEN** `brewFormula` remains `"sahil87/tap/wt"` and all Homebrew fallback tests pass unchanged

### wt-cli: Repository Docs & Badges Migration

#### R2: Migrate `README.md` badges and repository links to `shllai/*`
`README.md` MUST migrate all `sahil87/wt` badge and repository URLs (lines 5, 37) to `shllai/wt`, and migrate all `sahil87/shll` links (lines 50, 190) to `shllai/shll-cli`. The mandated `readme-extraction` toolkit blockquote (`> Part of [HexoKit](https://hexokit.com) — see all projects there.`), `https://shll.ai/install` commands, `https://shll.ai/wt/commands/` link, and `https://telemetry.hexokit.com` dashboard link MUST remain unchanged.

- **GIVEN** `README.md` after migration
- **WHEN** scanned for `sahil87` and checked against `shll standards readme-extraction`
- **THEN** zero `sahil87` references remain in `README.md`
- **AND** line 3 remains verbatim `> Part of [HexoKit](https://hexokit.com) — see all projects there.`
- **AND** release/downloads/stars badges and `git clone` point to `shllai/wt`, while `shll shell-install` and `contract-v1.md` point to `shllai/shll-cli`

#### R3: Migrate `docs/site/install.md` and `docs/site/workflows.md`
`docs/site/install.md` MUST update `sahil87/wt` → `shllai/wt` (lines 24, 65), `https://hexokit.com` → `https://shll.ai/install` (line 34), `sahil87/shll` → `shllai/shll-cli` (line 56), and `sahil87/fab-kit` → `shllai/fab-kit` (line 63). `docs/site/workflows.md` MUST update `https://hexokit.com` → `https://shll.ai/install` (line 135), update line 253 to remove `"Homebrew"` from the install-guide summary (`shll.ai install, manual install, and the shell wrapper.`), and update `sahil87/wt/releases` → `shllai/wt/releases` (line 254). Line 126 (`brew upgrade sahil87/tap/wt`) MUST remain intact because it documents the retained standalone `/Cellar/` Homebrew fallback.

- **GIVEN** `docs/site/install.md` and `docs/site/workflows.md` after migration
- **WHEN** checked for `sahil87/` and `hexokit.com`
- **THEN** neither file contains `https://hexokit.com`
- **AND** `docs/site/install.md` contains zero `sahil87` references
- **AND** the only `sahil87` reference in `docs/site/workflows.md` is the legacy `/Cellar/` fallback line (`brew upgrade sahil87/tap/wt`)

### wt-cli: Embedded Skill Bundle

#### R4: Remove Homebrew update prose from `docs/site/skill.md` and resync `src/cmd/wt/skill.md`
`docs/site/skill.md` line 57 MUST replace ``- `update` — self-update the binary via Homebrew.`` with ``- `update` — self-update the binary (delegates to `shll update wt`).``. `src/cmd/wt/skill.md` MUST be resynced via `./scripts/sync-skill.sh` so the embedded copy is byte-identical to `docs/site/skill.md` and within the ≤150-line budget.

- **GIVEN** the updated `docs/site/skill.md` and resynced `src/cmd/wt/skill.md`
- **WHEN** `cd src && go test ./...` executes
- **THEN** `TestSkill_EmbedMatchesCanonical`, `TestSkill_LineBudget`, and `TestSkill_CommandContract` all pass
- **AND** `wt skill` output contains ``- `update` — self-update the binary (delegates to `shll update wt`).`` with no `"via Homebrew"` prose

### wt-cli: Project Constitution & Scope Guardrails

#### R5: Update `fab/project/constitution.md` standards repo pointer and preserve Go module paths
`fab/project/constitution.md` line 38 (§ Toolkit Standards) MUST update `sahil87/shll` to `shllai/shll-cli`. `src/go.mod`, `src/go.sum`, all Go `github.com/sahil87/*` imports (including `github.com/sahil87/shll/src/telemetry`), `fab/project/constitution.md` lines 8 and 34, and `fab/project/context.md` line 11 (`Module path: github.com/sahil87/wt`) MUST remain untouched.

- **GIVEN** the repository after W1 completes
- **WHEN** inspected via `git diff`
- **THEN** `fab/project/constitution.md:38` references `shllai/shll-cli`
- **AND** `src/go.mod`, `src/go.sum`, `fab/project/context.md`, and Go `import` statements have zero diff

### Non-Goals

- Migrating Go module paths (`github.com/sahil87/wt` → `github.com/shllai/wt`) or telemetry imports (`github.com/sahil87/shll/src/telemetry`) — explicitly deferred to a separate coordinated cross-repo phase per Plan § Explicitly Deferred and Constitution § Module Path Stability.
- Removing or renaming `brewFormula = "sahil87/tap/wt"` in `src/internal/update/update.go` — `sahil87/homebrew-tap` is frozen under `sahil87` for legacy `/Cellar/` detection and fallback.
- Editing `docs/specs/` — human-curated pre-implementation specs outside W1 scope.

## Tasks

### Phase 2: Core Implementation

- [x] T001 Update `toolkitURL` from `"https://hexokit.com"` to `"https://shll.ai/install"` in `src/internal/update/update.go` (preserving `brewFormula = "sahil87/tap/wt"`) and update `TestRunNonBrewInstall` in `src/internal/update/update_test.go` <!-- R1 -->
- [x] T002 [P] Update shields badges and `sahil87/*` GitHub links (`shllai/wt` and `shllai/shll-cli`) in `README.md` while preserving the HexoKit blockquote and existing `shll.ai` / `telemetry.hexokit.com` links <!-- R2 -->
- [x] T003 [P] Update `sahil87/*` links, `https://hexokit.com` → `https://shll.ai/install` dev-build references, and the `See also` install-guide summary in `docs/site/install.md` and `docs/site/workflows.md` (preserving the legacy `brew upgrade sahil87/tap/wt` fallback note) <!-- R3 -->
- [x] T004 [P] Replace `"via Homebrew"` update prose in `docs/site/skill.md` and run `./scripts/sync-skill.sh` (`just sync-skill`) to refresh `src/cmd/wt/skill.md` <!-- R4 -->
- [x] T005 [P] Update `sahil87/shll` → `shllai/shll-cli` in `fab/project/constitution.md` (§ Toolkit Standards), verify Go module paths / `fab/project/context.md:11` are untouched, and run `just test` plus `shll standards` conformance checks on the touched surfaces <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/update/update.go` defines `toolkitURL = "https://shll.ai/install"` and preserves `brewFormula = "sahil87/tap/wt"`
- [x] A-002 R2: `README.md` contains zero `sahil87` links, points badges and clone URL to `shllai/wt`, points `shll shell-install` and `contract-v1.md` to `shllai/shll-cli`, and keeps line 3 verbatim (`> Part of [HexoKit](https://hexokit.com) — see all projects there.`)
- [x] A-003 R3: `docs/site/install.md` and `docs/site/workflows.md` use `shllai/*` links (`shll-cli` for `shll`, `fab-kit` for `fab-kit`, `wt` for `wt`), point dev-build guidance to `https://shll.ai/install`, remove `"Homebrew"` from `workflows.md:253`, and preserve the legacy `brew upgrade sahil87/tap/wt` fallback line
- [x] A-004 R4: `docs/site/skill.md` and `src/cmd/wt/skill.md` are byte-identical, within ≤150 lines, and describe `update` as delegating to `shll update wt` with no `"via Homebrew"` prose
- [x] A-005 R5: `fab/project/constitution.md:38` references `shllai/shll-cli`, while `src/go.mod`, `src/go.sum`, Go `github.com/sahil87/*` imports, `fab/project/constitution.md:8,34`, and `fab/project/context.md:11` remain unchanged

### Behavioral Correctness

- [x] A-006 R1: `TestRunNonBrewInstall` in `src/internal/update/update_test.go` asserts `"https://shll.ai/install"` and passes along with all other tests in `cd src && go test ./...`
- [x] A-007 R4: `TestSkill_EmbedMatchesCanonical`, `TestSkill_LineBudget`, and `TestSkill_CommandContract` pass under `cd src && go test ./...`

### Scenario Coverage

- [x] A-008 R1: Non-managed (`installNone`) `wt update` output points to `https://shll.ai/install` and never mentions `https://hexokit.com` or `brew install sahil87/tap/wt`
- [x] A-009 R2: `README.md` and `docs/site/` conform to `shll standards` (`readme-extraction`, `skill`, `update`, `install-composition`)

### Edge Cases & Error Handling

- [x] A-010 R1: Standalone `/Cellar/` Homebrew fallback (`TestRunSkipBrewUpdate`, `TestRunBrewMigratesWhenShllPresent`, `TestNewBoundedBrewCmd_GracefulSIGTERM`) remains intact and passes

### Code Quality

- [x] A-011 Pattern consistency: Edits follow existing naming, formatting, and test patterns in `src/internal/update/` and `docs/site/`
- [x] A-012 No unnecessary duplication: Embedded `src/cmd/wt/skill.md` is synced via `./scripts/sync-skill.sh` rather than hand-duplicated
- [x] A-013 Named constants (code-quality.md): `toolkitURL` remains a named package constant in `src/internal/update/update.go` with no inline magic URL literals

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Change `toolkitURL` to `"https://shll.ai/install"` while keeping `brewFormula = "sahil87/tap/wt"` | Mandated by Plan Decisions, Rule 7, and W1 Brief items 1 & 5 | S:95 R:95 A:95 D:95 |
| 2 | Confident | Keep `fab/project/context.md:11` (`Module path: github.com/sahil87/wt`) unchanged | Line 11 documents the actual `src/go.mod` module path (no other `sahil87` reference exists in `context.md`); Plan Rule 7, W1 Brief item 5, and Constitution § Module Path Stability forbid changing Go module paths | S:60 R:95 A:80 D:75 |
| 3 | Confident | Rewrite `docs/site/skill.md:57` as ``- `update` — self-update the binary (delegates to `shll update wt`).`` and `docs/site/workflows.md:253` as `shll.ai install, manual install, and the shell wrapper.` | Removes deprecated Homebrew prose concisely, matching `workflows.md:20` and `install.md:7` while staying within the 150-line skill budget | S:65 R:90 A:80 D:70 |

3 assumptions (1 certain, 2 confident, 0 tentative).
