# Intake: Migrate `wt` to `shllai` GitHub Org and `shll.ai/install`

**Change**: 261218-vw21-shllai-org-migration
**Created**: 2026-12-18

## Origin

> Execute step W1 (Update update.go (shll.ai/install), docs & embedded skill.md (remove Homebrew update prose, switch to shllai/*)) of the plan at /home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-org-migration.md. Read the whole plan first (Decisions and Rules bind you), then implement only the W1 Brief.

One-shot invocation from the cross-repo migration plan `/home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-org-migration.md` (Wave 1, step **W1**). All architectural decisions and guardrails are fixed in the plan's **Decisions Already Taken** and **Rules for the Operator Executing This Plan** sections and are reproduced verbatim in scope below.

## Why

All shll/HexoKit toolkit repositories were transferred from `github.com/sahil87/*` to `github.com/shllai/*` (with `sahil87/shll` renamed to `shllai/shll-cli`), and `sahil87/homebrew-tap` is deprecated and frozen as a read-only migration bridge. In `wt`:

1. **Stale install pointer in `wt update` and docs:** `src/internal/update/update.go` points non-managed / dev builds to `https://hexokit.com`, and `docs/site/install.md` and `docs/site/workflows.md` mirror that URL. Across the toolkit, `https://shll.ai/install` is the single canonical install URL.
2. **Stale `sahil87/*` GitHub links and badges:** `README.md`, `docs/site/install.md`, `docs/site/workflows.md`, and `fab/project/constitution.md` still link to `github.com/sahil87/wt`, `github.com/sahil87/shll`, `github.com/sahil87/fab-kit`, and `img.shields.io/github/*/sahil87/wt`, relying on fragile GitHub 301 transfer redirects (and pointing to the renamed `sahil87/shll` instead of `shllai/shll-cli`).
3. **Outdated Homebrew prose in embedded skill & docs:** `docs/site/skill.md` (and its embedded copy `src/cmd/wt/skill.md`) still describes `wt update` as `"self-update the binary via Homebrew."`, and `docs/site/workflows.md` still summarizes the install guide as `"Homebrew, manual install, and the shell wrapper."` — contradicting the shipped `shll update wt` delegation behavior and the deprecation of `sahil87/homebrew-tap`.

Leaving these stale causes users and agents reading `wt skill`, `wt update`, `README.md`, or `hexokit.com` (once `Refresh: README` pulls updated docs) to follow outdated repo links, wrong install URLs, or deprecated Homebrew instructions.

## What Changes

### 1. Update `toolkitURL` in `src/internal/update/update.go` and tests

- **`src/internal/update/update.go:30`**: Change:
  ```go
  toolkitURL = "https://hexokit.com"
  ```
  to:
  ```go
  toolkitURL = "https://shll.ai/install"
  ```
  So for `installNone` (non-managed / dev builds), `update.Run` prints:
  ```
  wt <version> was not installed via shll or Homebrew.
  Upgrade it however you installed it, or install the toolkit via https://shll.ai/install
  ```
- **Preserve unchanged**: `brewFormula = "sahil87/tap/wt"` on line 34 (legacy `/Cellar/` Homebrew fallback MUST keep `sahil87/tap/wt` per Plan Decisions & Rule 7).
- **`src/internal/update/update_test.go:120`**: Update `TestRunNonBrewInstall` expected substring from `"https://hexokit.com"` to `"https://shll.ai/install"`. Keep the negative assertion `!strings.Contains(out, "brew install sahil87/tap/wt")` on line 126 intact.

### 2. Migrate `README.md` badges and GitHub links to `shllai/*`

Update all repository references in `README.md`:
- **Line 5 (badges)**:
  - `https://img.shields.io/github/v/release/sahil87/wt` → `https://img.shields.io/github/v/release/shllai/wt`
  - `https://github.com/sahil87/wt/releases` → `https://github.com/shllai/wt/releases` (both release and downloads badges)
  - `https://img.shields.io/github/downloads/sahil87/wt/total` → `https://img.shields.io/github/downloads/shllai/wt/total`
  - `https://img.shields.io/github/stars/sahil87/wt?style=social` → `https://img.shields.io/github/stars/shllai/wt?style=social`
  - `https://github.com/sahil87/wt/stargazers` → `https://github.com/shllai/wt/stargazers`
- **Line 37**: `git clone https://github.com/sahil87/wt` → `git clone https://github.com/shllai/wt`
- **Line 50**: `https://github.com/sahil87/shll#shll-shell-install--wire-the-rc-file-recommended` → `https://github.com/shllai/shll-cli#shll-shell-install--wire-the-rc-file-recommended`
- **Line 190**: `https://github.com/sahil87/shll/blob/main/src/telemetry/contract-v1.md` → `https://github.com/shllai/shll-cli/blob/main/src/telemetry/contract-v1.md`
- **Preserve unchanged**:
  - Line 3: `> Part of [HexoKit](https://hexokit.com) — see all projects there.` (`readme-extraction` mandated blockquote)
  - Lines 16 & 22: already `https://shll.ai/install`
  - Line 88: already `https://shll.ai/wt/commands/`
  - Line 188: `https://telemetry.hexokit.com` (public telemetry dashboard)

### 3. Migrate `docs/site/install.md` and `docs/site/workflows.md`

- **`docs/site/install.md`**:
  - Line 24: `git clone https://github.com/sahil87/wt` → `git clone https://github.com/shllai/wt`
  - Line 34: `[https://hexokit.com](https://hexokit.com)` → `[https://shll.ai/install](https://shll.ai/install)` (matching `update.go`'s `toolkitURL`)
  - Line 56: `https://github.com/sahil87/shll#shll-shell-install--wire-the-rc-file-recommended` → `https://github.com/shllai/shll-cli#shll-shell-install--wire-the-rc-file-recommended`
  - Line 63: `[fab-kit](https://github.com/sahil87/fab-kit)` → `[fab-kit](https://github.com/shllai/fab-kit)`
  - Line 65: ``([`sahil87/wt`](https://github.com/sahil87/wt))`` → ``([`shllai/wt`](https://github.com/shllai/wt))``
- **`docs/site/workflows.md`**:
  - Line 135: `[https://hexokit.com](https://hexokit.com)` → `[https://shll.ai/install](https://shll.ai/install)` (matching `update.go`'s `toolkitURL`)
  - Line 253: `- [Install guide](./install.md) — Homebrew, manual install, and the shell wrapper.` → `- [Install guide](./install.md) — shll.ai install, manual install, and the shell wrapper.`
  - Line 254: `[Releases](https://github.com/sahil87/wt/releases)` → `[Releases](https://github.com/shllai/wt/releases)`
  - **Preserve unchanged**: Line 126 (`brew upgrade sahil87/tap/wt`), which accurately documents the retained legacy `/Cellar/` Homebrew fallback when `shll` is absent.

### 4. Update `docs/site/skill.md` and sync `src/cmd/wt/skill.md`

- **`docs/site/skill.md:57`**: Replace:
  ```markdown
  - `update` — self-update the binary via Homebrew.
  ```
  with:
  ```markdown
  - `update` — self-update the binary (delegates to `shll update wt`).
  ```
  (Removes deprecated Homebrew update prose while staying single-line and within the ≤150-line budget pinned by `TestSkill_LineBudget`.)
- Run `just sync-skill` (`./scripts/sync-skill.sh`) so `src/cmd/wt/skill.md` is byte-identical to `docs/site/skill.md` (verified by `TestSkill_EmbedMatchesCanonical`).

### 5. Update `fab/project/constitution.md` (and keep `fab/project/context.md:11` truthful)

- **`fab/project/constitution.md:38`** (§ Toolkit Standards): Change `sahil87/shll repository's docs/site/standards/ tree` → `shllai/shll-cli repository's docs/site/standards/ tree`.
- **Preserve unchanged**:
  - `fab/project/constitution.md:8` (`github.com/sahil87/shll/src/telemetry`) — Go import path (out of scope per Plan Decisions & Rule 7).
  - `fab/project/constitution.md:34` (`The Go module path is github.com/sahil87/wt.`) — Go module path (out of scope; changing it requires a MAJOR constitution bump).
  - `fab/project/context.md:11` (`- **Module path**: \`github.com/sahil87/wt\``) — although W1 Brief item 4 cites `fab/project/context.md:11`, inspection confirms line 11 is strictly the Go module path matching `src/go.mod:1` (and there are no other `sahil87` occurrences in `context.md`). Per Plan Decisions, Rule 7, W1 Brief item 5, and Constitution § Module Path Stability, Go module paths MUST NOT be touched, so `context.md:11` stays `github.com/sahil87/wt` to remain accurate.

### 6. Explicit Out-of-Scope Guardrails (Binding from Plan)

- Do **NOT** touch `src/go.mod`, `src/go.sum`, or any Go `import "github.com/sahil87/..."` paths (including `github.com/sahil87/shll/src/telemetry v0.2.1`).
- Do **NOT** rename `brewFormula = "sahil87/tap/wt"` in `src/internal/update/update.go:34` or remove legacy `/Cellar/` fallback behavior.
- Do **NOT** alter `docs/specs/` (human-curated pre-implementation specs outside W1 scope).
- Per Constitution § Toolkit Standards, verify conformance of the touched surfaces (`README.md`, `docs/site/`, `wt skill`, `wt update`) against `shll standards` (`readme-extraction`, `skill`, `update`, `install-composition`) and run `just test` (`cd src && go test ./...`).

## Affected Memory

- `wt-cli/update-command-contract`: (modify) Update the documented `installNone` dev-build guidance output URL from `https://hexokit.com` to `https://shll.ai/install`.
- `wt-cli/toolkit-standards-conformance`: (modify) Update the `update` standard verdict's dev-build pointer URL (`https://hexokit.com` → `https://shll.ai/install`) and the canonical upstream standards repo pointer (`sahil87/shll` → `shllai/shll-cli`).

## Impact

- **Runtime binary (`wt`)**:
  - `wt update` on non-managed / dev builds prints `https://shll.ai/install` instead of `https://hexokit.com`.
  - `wt skill` embedded output updates line 57 (`update` subcommand summary) to remove `"via Homebrew"` and describe delegation to `shll update wt`.
- **Tests**: `src/internal/update/update_test.go` (`TestRunNonBrewInstall`), plus `src/cmd/wt/skill_test.go` (`TestSkill_EmbedMatchesCanonical`, `TestSkill_LineBudget`) and full `just test` suite.
- **Docs & project metadata**: `README.md`, `docs/site/install.md`, `docs/site/workflows.md`, `docs/site/skill.md`, `src/cmd/wt/skill.md`, `fab/project/constitution.md`.
- **No breaking changes**: No CLI flags, exit codes, JSON schemas, Go module paths, or legacy Homebrew `/Cellar/` fallback paths change.

## Open Questions

None — all scope items and guardrails are settled in `/home/sahil/code/shllai/hexokit/fab/plans/sahil/26-12-18-shllai-org-migration.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Change `toolkitURL` in `src/internal/update/update.go:30` and matching doc/test references to `https://shll.ai/install` | Explicitly mandated by Plan § Decisions Already Taken, Rule 7, and W1 Brief item 1 | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep `src/go.mod`, `github.com/sahil87/shll/src/telemetry` imports, and `brewFormula = "sahil87/tap/wt"` untouched | Explicitly mandated by Plan § Decisions Already Taken, Rule 7, W1 Brief item 5, and Constitution § Module Path Stability | S:95 R:90 A:100 D:100 |
| 3 | Confident | Leave `fab/project/context.md:11` (`Module path: github.com/sahil87/wt`) unchanged despite W1 Brief item 4 listing `context.md:11` | Inspected `fab/project/context.md`: line 11 is strictly the Go module path matching `src/go.mod:1` with no other `sahil87` lines; altering it would misstate `src/go.mod` and contradict Plan Rule 7 + W1 Brief item 5 | S:60 R:95 A:80 D:75 |
| 4 | Confident | Rewrite `docs/site/skill.md:57` as ``- `update` — self-update the binary (delegates to `shll update wt`).`` and `docs/site/workflows.md:253` as `shll.ai install, manual install, and the shell wrapper.` | W1 Brief directs removing Homebrew update prose without pinning exact wording; phrasing mirrors `docs/site/workflows.md:20` and `docs/site/install.md:7` while keeping `skill.md` single-line and under the 150-line budget | S:65 R:90 A:80 D:70 |
| 5 | Certain | Keep `README.md:3` HexoKit blockquote, `README.md:188` `telemetry.hexokit.com`, and `docs/site/workflows.md:126` legacy `brew upgrade sahil87/tap/wt` fallback note unchanged | Brand/dashboard URLs are not install URLs (`readme-extraction` mandates line 3), and `sahil87/tap/wt` accurately documents the retained standalone `/Cellar/` fallback | S:90 R:95 A:95 D:95 |
| 6 | Confident | Leave `docs/specs/` untouched | W1 Brief scopes edits to `update.go`, `README.md`, `docs/site/{install,workflows,skill}.md`, `src/cmd/wt/skill.md`, and `fab/project/constitution.md`; `docs/specs/` holds pre-implementation specs outside W1 | S:70 R:95 A:75 D:70 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
