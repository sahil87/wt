# Intake: Drop Homebrew Tap CI from Release Workflow

**Change**: 261217-u5tg-drop-homebrew-tap-ci
**Created**: 2026-12-17

## Origin

> Execute step T3 (Remove Update Homebrew tap from .github/workflows/release.yml and delete .github/formula-template.rb) of the plan at /home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md. Read the whole plan first (Decisions and Rules bind you), then implement only the T3 Brief for wt.

Initiated as a one-shot operator dispatch executing step **T3** of the locked cross-repo plan `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md` (Wave 2, post-`G1` `shll.ai` cutover).

Binding decisions from the plan (do not reopen):
- `shll v0.3.10+` installs and upgrades all roster tools directly from GitHub Releases (SHA256-verified against `checksums.txt`), with `https://shll.ai/versions.json` generated directly from the GitHub Releases API every 2 hours.
- `sahil87/homebrew-tap` is permanently frozen at `shll 0.3.12` + `hexokit 3.44.0` as a read-only migration bridge for legacy Homebrew users — neither deleted nor pushed to by release CI.
- All 8 tool repos (`shll`, `hexokit`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`) drop the `Update Homebrew tap` step and `.github/formula-template.rb` from release CI. Unlike `fab-kit`, `gig`, and `tu`, `wt` (`T3`) has no repo-specific formula generator scripts or formula tests.
- Revoking/deleting the unused `HOMEBREW_TAP_TOKEN` repository secret across the 8 repos is post-Wave-2 operator housekeeping outside this change.

## Why

1. **Zero-value CI fragility and secret overhead.** Every `wt` tag release currently clones `sahil87/homebrew-tap`, renders `.github/formula-template.rb` via `sed`, commits `Formula/wt.rb`, rebases against concurrent tap writers, and pushes using `secrets.HOMEBREW_TAP_TOKEN`. Because `shll` now downloads `wt-{os}-{arch}.tar.gz` and `checksums.txt` directly from GitHub Releases and `sahil87/homebrew-tap` is frozen as a migration bridge, this step provides no user value while keeping an external cross-repo push token (`HOMEBREW_TAP_TOKEN`) alive and risking release job failures on tap races or token expiry.
2. **Documentation and release-script drift.** Leaving `.github/formula-template.rb` and tap-push claims in `scripts/release.sh`, `justfile`, `README.md`, `docs/specs/build-and-release.md`, `docs/specs/index.md`, and `docs/memory/wt-cli/update-command-contract.md` would contradict actual release behavior and mislead maintainers into believing releases still update `Formula/wt.rb` or require `HOMEBREW_TAP_TOKEN`.
3. **Why retire CI while keeping runtime fallback.** Retiring CI tap pushes stops pushing new formulas while leaving `wt update`'s runtime `/Cellar/` fallback and `shll` migration delegation intact so existing legacy Homebrew users can still upgrade cleanly onto `shll`.

## What Changes

### 1. Remove `Update Homebrew tap` step from `.github/workflows/release.yml`

Delete the final step in `.github/workflows/release.yml` (`- name: Update Homebrew tap`, lines 110–144), which computes per-tarball SHA256s for Homebrew, clones `sahil87/homebrew-tap` using `secrets.HOMEBREW_TAP_TOKEN`, renders `.github/formula-template.rb`, commits `Formula/wt.rb`, rebases, and pushes.

Preserve all preceding steps untouched:
- `actions/checkout` (with `fetch-depth: 0`)
- `Create tag (manual dispatch)`
- `actions/setup-go`
- `Extract version from tag` (leave `tag` and `version` outputs intact to keep the diff strictly scoped)
- `Cross-compile` — MUST continue building all 4 targets (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`) and generating `dist/checksums.txt` via `(cd ../dist && LC_ALL=C sha256sum wt-*.tar.gz > checksums.txt)`
- `Determine release notes base tag`
- `Create GitHub Release` (`softprops/action-gh-release`) uploading both `dist/*.tar.gz` and `dist/checksums.txt`

The file ends cleanly after `previous_tag: ${{ steps.release-base.outputs.base_tag }}`.

### 2. Delete `.github/formula-template.rb`

Remove `.github/formula-template.rb` completely. No Go source, test, script, or `justfile` recipe references it.

### 3. Update release scripts, `justfile`, `README.md`, and specs

Update stale references to automatic Homebrew tap pushes and Homebrew-based installation:

- **`scripts/release.sh`**:
  - Header comment (lines 6–7):
    ```bash
    # CI takes over from the tag push to cross-compile, package, and create
    # the GitHub Release. (see .github/workflows/release.yml)
    ```
  - Final output line (line 103):
    ```bash
    echo "Done — $new_tag pushed. CI will cross-compile and create the GitHub Release."
    ```
- **`justfile`**:
  - Comment above `release` recipe (lines 20–21):
    ```just
    # CI (.github/workflows/release.yml) takes over from there to cross-compile and
    # create the GitHub Release. Working tree must be clean.
    ```
- **`README.md`**:
  - Line 18 under `## Install` currently reads:
    `Installs wt (plus the shll meta-CLI) via Homebrew, handling tap trust automatically. To install the entire shll toolkit instead:`
  - Update to match `docs/site/install.md` and the toolkit `install-composition` standard (Policy B):
    `Installs wt (plus the shll meta-CLI) directly from GitHub Releases into \`~/.local/share/shll/\`. To install the entire shll toolkit instead:`
  - Preserve both `curl -fsSL https://shll.ai/install | sh -s -- wt` and `curl -fsSL https://shll.ai/install | sh` blocks untouched.
- **`docs/specs/build-and-release.md`**:
  - Update intro line: `How the \`wt\` binary is built locally and released to GitHub.` (remove `+ Homebrew`).
  - Under `## CI workflow`: note that step 3 also generates `checksums.txt`, step 5 attaches all four tarballs plus `checksums.txt` to the GitHub Release, and remove step 6 (**Updates the Homebrew tap**) along with the trailing `brew install sahil87/tap/wt` snippet.
  - Remove the obsolete `## Pre-Release Setup` section (`HOMEBREW_TAP_TOKEN` secret and `Formula/wt.rb` placeholder) — releases require no extra repo secrets beyond the default `GITHUB_TOKEN` (`contents: write`).
- **`docs/specs/index.md`**:
  - Update the `build-and-release.md` row description to remove `Homebrew tap update, pre-release setup` (e.g., `Local build (\`just build\`/\`scripts/build.sh\`), tag-driven release flow, cross-compile matrix, GitHub Release publishing.`).

### 4. Explicitly Out of Scope (Preserve As-Is)

- **`src/cmd/wt/update.go`, `src/internal/update/update.go`, and their tests**: Keep the runtime `wt update` delegation to `shll update wt`, the standalone `/Cellar/` Homebrew fallback, and both visible `--skip-brew-update` / `--no-brew-update` flags untouched.
- **`docs/site/install.md` and `docs/site/workflows.md`**: `install.md` already documents direct GitHub Release installation; `workflows.md` documents the preserved runtime fallback in `wt update`.
- **`HOMEBREW_TAP_TOKEN` GitHub repository secret**: Deleted separately by the operator after all 8 repos merge.

## Affected Memory

- `wt-cli/update-command-contract`: (modify) Update `### Release packaging — checksums.txt` to remove the statement that the Homebrew tap update step (`Formula/wt.rb`) remains active for transition compatibility, recording instead that `.github/workflows/release.yml` publishes only to GitHub Releases (`wt-{os}-{arch}.tar.gz` + `checksums.txt`) and no longer pushes to `sahil87/homebrew-tap`.

## Impact

- **CI / Release pipeline**: `.github/workflows/release.yml` (step removed), `.github/formula-template.rb` (deleted).
- **Release tooling & docs**: `scripts/release.sh`, `justfile`, `README.md`, `docs/specs/build-and-release.md`, `docs/specs/index.md`.
- **Memory**: `docs/memory/wt-cli/update-command-contract.md` (updated at hydrate).
- **Go codebase & tests**: No Go source changes; `just test` (`cd src && go test ./...`) must remain green, and `.github/workflows/release.yml` must remain valid YAML with `checksums.txt` generation and release upload intact.

## Open Questions

None — all design decisions are locked by the cross-repo plan `/home/sahil/code/sahil87/hexokit/fab/plans/sahil/26-12-17-shll-ai-plumbing-and-tap-retirement.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Remove `Update Homebrew tap` step from `.github/workflows/release.yml` and delete `.github/formula-template.rb` | Locked by plan T3 ("Decisions Already Taken — Do Not Reopen at Intake") and user prompt | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep `dist/checksums.txt` generation and GitHub Release upload unchanged in `.github/workflows/release.yml` | Required by `wt-cli/update-command-contract` and `shll` direct-download verification; T3 only retires the tap push | S:90 R:90 A:95 D:95 |
| 3 | Certain | Update stale Homebrew tap/install references in `scripts/release.sh`, `justfile`, `README.md`, `docs/specs/build-and-release.md`, and `docs/specs/index.md` | Plan T3 explicitly calls to update README/memory lines referencing tap pushes; `README.md` line 18 aligns with `docs/site/install.md` and `install-composition` Policy B | S:80 R:95 A:85 D:85 |
| 4 | Certain | Leave runtime `wt update` `/Cellar/` Homebrew fallback and flags (`src/cmd/wt/update.go`, `src/internal/update/update.go`) untouched | Governed by `wt-cli/update-command-contract` and toolkit `update` standard for legacy installs; outside T3's CI-retirement scope | S:85 R:90 A:95 D:90 |
| 5 | Certain | Keep `version` output in `Extract version from tag` step of `.github/workflows/release.yml` | Harmless existing output; preserves minimal diff strictly scoped to removing the `Update Homebrew tap` step | S:70 R:95 A:90 D:80 |

5 assumptions (5 certain, 0 confident, 0 tentative, 0 unresolved).
