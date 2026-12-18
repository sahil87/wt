// Package update implements `wt update` — self-upgrade by delegating up to
// `shll update wt` when shll is available, with a `/Cellar/` Homebrew fallback
// for standalone Homebrew-only hosts.
//
// The brew formula is referenced by its fully-qualified name (sahil87/tap/wt)
// to avoid any ambiguity with same-named entries from other taps. This package
// uses os/exec directly (no internal/proc wrapper) — consistent with the rest
// of the wt codebase, which has no centralized subprocess routing.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	// shllToolName is the roster name passed to `shll update <tool>`.
	shllToolName = "wt"
	// toolkitURL is the centralized install pointer (Policy B of the toolkit
	// install-composition standard).
	toolkitURL = "https://shll.ai/install"
	// brewFormula is the fully-qualified tap formula used in the standalone
	// Homebrew fallback. The fully-qualified form disambiguates against any
	// same-named formula or cask in Homebrew core.
	brewFormula = "sahil87/tap/wt"
)

// Bounds for the brew metadata calls in the Homebrew fallback. Per the toolkit
// update standard's brew-handling clause, any bound must be generous (sized for
// a network transfer, not a local command) and terminate gracefully — SIGTERM
// plus a grace period, never SIGKILL. `brew upgrade` is deliberately unbounded
// (see runBrewFallback): brew can legitimately block for minutes, the call is
// interactive and stream-inheriting, and Ctrl-C (SIGINT, which brew traps and
// unwinds) remains the user's escape.
const (
	brewUpdateTimeout = 5 * time.Minute
	brewInfoTimeout   = 60 * time.Second
	// brewGraceDelay is how long a bounded brew subprocess gets to unwind
	// after the graceful SIGTERM before the runtime force-kills it.
	brewGraceDelay = 10 * time.Second
)

// installKind classifies how the running `wt` binary was installed.
type installKind int

const (
	installNone installKind = iota
	installShll
	installBrew
)

// ErrBrewNotFound is returned by Run when the `brew` executable cannot be
// located on PATH during the Homebrew fallback. The cobra wrapper in cmd/wt
// detects this sentinel and maps it to a typed exit so the user sees only the
// single hint Run prints to errOut (and not a duplicate cobra-formatted error
// line).
var ErrBrewNotFound = errors.New("brew not found on PATH")

// ErrShllNotFound is returned by Run when the binary is shll-managed but the
// `shll` executable cannot be located on PATH. The cobra wrapper in cmd/wt
// maps it to a typed exit without printing a duplicate error line.
var ErrShllNotFound = errors.New("shll not found on PATH")

// DelegatedExitError wraps a non-zero exit code from `shll update wt`. Because
// shll already streamed its own diagnostics to stderr, the cobra wrapper in
// cmd/wt exits directly with Code via wt.Exit without printing another error.
type DelegatedExitError struct {
	Code int
}

func (e *DelegatedExitError) Error() string {
	return fmt.Sprintf("shll update exited with code %d", e.Code)
}

// newBoundedBrewCmd builds a context-bounded brew command that terminates
// GRACEFULLY on expiry: ctx cancellation sends SIGTERM (trappable — brew can
// finish or roll back its transaction) instead of exec.CommandContext's
// default SIGKILL, and WaitDelay grants a grace period before the runtime's
// forced kill. Every bounded brew call site MUST go through this helper so no
// code path can SIGKILL a package-manager subprocess mid-transaction (the
// toolkit update standard's brew-handling MUST).
func newBoundedBrewCmd(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "brew", args...)
	cmd.Cancel = func() error {
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = brewGraceDelay
	return cmd
}

// Run self-updates the wt binary.
//
// Dispatch order:
//   - shll-managed (`shll/libexec` or `shll/bin`): delegates to `shll update wt`
//     (returns ErrShllNotFound if `shll` is not on PATH).
//   - Homebrew-installed (`/Cellar/`): delegates to `shll update wt` when `shll`
//     is on PATH (migrating off Homebrew), otherwise falls back to the
//     standalone Homebrew upgrade flow.
//   - Neither (dev build / hand-placed binary): prints manual-update guidance
//     to out and returns nil without invoking shll or brew.
//
// skipBrewUpdate is accepted as a no-op when delegating to `shll` (retained for
// backward compatibility with older `shll` binaries passing
// `--skip-brew-update`), and skips ONLY the internal `brew update` tap-metadata
// refresh in the standalone Homebrew fallback.
//
// currentVersion is the binary's reported version (e.g. "v0.1.0").
func Run(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer) error {
	switch detectInstallKind() {
	case installNone:
		fmt.Fprintf(out, "wt %s was not installed via shll or Homebrew.\n", currentVersion)
		fmt.Fprintf(out, "Upgrade it however you installed it, or install the toolkit via %s\n", toolkitURL)
		return nil

	case installShll:
		shllPath, err := exec.LookPath("shll")
		if err != nil {
			fmt.Fprintln(errOut, "wt update: shll not found on PATH.")
			return ErrShllNotFound
		}
		return delegateToShll(context.Background(), shllPath, out, errOut)

	case installBrew:
		if shllPath, err := exec.LookPath("shll"); err == nil {
			return delegateToShll(context.Background(), shllPath, out, errOut)
		}
		return runBrewFallback(skipBrewUpdate, currentVersion, out, errOut)
	}

	return nil
}

// delegateToShll invokes `shll update wt`, streaming stdio cleanly and
// propagating non-zero exit codes via *DelegatedExitError.
func delegateToShll(ctx context.Context, shllPath string, out, errOut io.Writer) error {
	cmd := exec.CommandContext(ctx, shllPath, "update", shllToolName)
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = errOut
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &DelegatedExitError{Code: exitErr.ExitCode()}
		}
		return fmt.Errorf("shll update failed: %w", err)
	}
	return nil
}

// runBrewFallback runs the standalone Homebrew upgrade flow when the binary
// lives under `/Cellar/` and `shll` is not on PATH.
func runBrewFallback(skipBrewUpdate bool, currentVersion string, out, errOut io.Writer) error {
	fmt.Fprintf(out, "Current version: %s\n", currentVersion)
	fmt.Fprintln(out, "Checking for updates...")

	if !skipBrewUpdate {
		ctx, cancel := context.WithTimeout(context.Background(), brewUpdateTimeout)
		cmd := newBoundedBrewCmd(ctx, "update", "--quiet")
		cmd.Stderr = os.Stderr
		_, err := cmd.Output()
		cancel()
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				fmt.Fprintln(errOut, "wt update: brew not found on PATH.")
				return ErrBrewNotFound
			}
			return fmt.Errorf("brew update failed: %w", err)
		}
	}

	latest, err := brewLatestVersion()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			fmt.Fprintln(errOut, "wt update: brew not found on PATH.")
			return ErrBrewNotFound
		}
		return fmt.Errorf("could not determine latest version: %w", err)
	}

	if normalizeVersion(latest) == normalizeVersion(currentVersion) {
		fmt.Fprintf(out, "Already up to date (%s).\n", currentVersion)
		return nil
	}

	fmt.Fprintf(out, "Updating %s → v%s...\n", currentVersion, normalizeVersion(latest))

	// No timeout on `brew upgrade` — the standard forbids a short hard bound
	// (an un-timed GitHub API call inside brew can block for minutes), and a
	// kill landing between `brew unlink` and `brew link` corrupts the keg.
	// The call inherits the user's streams; Ctrl-C (SIGINT) is the escape.
	upCmd := exec.Command("brew", "upgrade", brewFormula)
	upCmd.Stdin = os.Stdin
	upCmd.Stdout = os.Stdout
	upCmd.Stderr = os.Stderr
	if err := upCmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			fmt.Fprintln(errOut, "wt update: brew not found on PATH.")
			return ErrBrewNotFound
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("brew upgrade exited with code %d", exitErr.ExitCode())
		}
		return fmt.Errorf("brew upgrade failed: %w", err)
	}

	fmt.Fprintf(out, "Updated to v%s.\n", normalizeVersion(latest))
	return nil
}

// brewLatestVersion queries Homebrew for the latest stable version of the
// tap formula. Returns the bare version string (e.g. "0.1.1") with no `v`
// prefix — that's how brew reports it in `versions.stable`.
func brewLatestVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), brewInfoTimeout)
	defer cancel()
	cmd := newBoundedBrewCmd(ctx, "info", "--json=v2", brewFormula)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var info struct {
		Formulae []struct {
			Versions struct {
				Stable string `json:"stable"`
			} `json:"versions"`
		} `json:"formulae"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return "", err
	}
	if len(info.Formulae) == 0 || info.Formulae[0].Versions.Stable == "" {
		return "", errors.New("no stable version found in brew info output")
	}
	return info.Formulae[0].Versions.Stable, nil
}

// detectInstallKind resolves how the running `wt` binary was installed.
//
// Test seams: WT_TEST_FORCE_SHLL=1 forces installShll and WT_TEST_FORCE_BREW=1
// forces installBrew so tests can exercise every dispatch path without real
// shll or Homebrew installs. Mirrors WT_TEST_NO_LAUNCH=1 at
// internal/worktree/apps.go. Neither env var is set in production.
func detectInstallKind() installKind {
	if os.Getenv("WT_TEST_FORCE_SHLL") == "1" {
		return installShll
	}
	if os.Getenv("WT_TEST_FORCE_BREW") == "1" {
		return installBrew
	}
	self, err := os.Executable()
	if err != nil {
		return installNone
	}
	real, err := filepath.EvalSymlinks(self)
	if err != nil {
		real = ""
	}
	return classifyInstallPath(self, real, os.Getenv("SHLL_HOME"))
}

// classifyInstallPath determines installKind from the raw executable path,
// its symlink-resolved target, and the optional SHLL_HOME override.
func classifyInstallPath(self, real, shllHome string) installKind {
	selfSlash := filepath.ToSlash(self)
	realSlash := filepath.ToSlash(real)
	homeSlash := strings.TrimRight(filepath.ToSlash(shllHome), "/")

	if isShllPath(selfSlash, homeSlash) || isShllPath(realSlash, homeSlash) {
		return installShll
	}
	if strings.Contains(realSlash, "/Cellar/") {
		return installBrew
	}
	return installNone
}

// isShllPath reports whether a slash-normalized binary path sits inside
// shll's managed `libexec/` or `bin/` layout.
func isShllPath(p, shllHome string) bool {
	if p == "" {
		return false
	}
	if strings.Contains(p, "/shll/libexec/") || strings.Contains(p, "/shll/bin/") {
		return true
	}
	if shllHome != "" {
		if strings.HasPrefix(p, shllHome+"/libexec/") || strings.HasPrefix(p, shllHome+"/bin/") {
			return true
		}
	}
	return false
}

// isBrewInstalled reports whether the running binary resolves under a Homebrew
// Cellar directory (or WT_TEST_FORCE_BREW=1 is set).
func isBrewInstalled() bool {
	return detectInstallKind() == installBrew
}

// normalizeVersion strips a single leading "v" so we can compare the binary's
// `git describe`-derived version (e.g. "v0.1.0") against brew's bare report
// ("0.1.0"). It does NOT do semver parsing — string equality after normalize
// is sufficient because both sides come from the same canonical source (the
// release tag).
func normalizeVersion(v string) string {
	return strings.TrimPrefix(v, "v")
}
