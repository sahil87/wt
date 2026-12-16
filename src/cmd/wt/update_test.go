package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUpdate_NonBrewBranch asserts that `wt update` is registered, accepts no
// args, and reaches the internal/update.Run code path. We exploit the fact
// that `go test` binaries live neither under shll/ nor under /Cellar/, so the
// function short-circuits to the dev-build guidance branch without hitting
// shll or brew.
func TestUpdate_NonBrewBranch(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update")
	if r.ExitCode != 0 {
		t.Fatalf("wt update on dev binary failed (exit %d)\nstdout: %s\nstderr: %s",
			r.ExitCode, r.Stdout, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "was not installed via shll or Homebrew") {
		t.Fatalf("expected dev-build hint in stdout, got:\n%s", r.Stdout)
	}
}

// TestUpdate_RejectsArgs verifies cobra.NoArgs enforcement on the update
// subcommand: passing an extra positional arg surfaces a non-zero exit via
// main.go's error path (runWt invokes the built binary as a subprocess).
func TestUpdate_RejectsArgs(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update", "extra")
	if r.ExitCode == 0 {
		t.Fatalf("expected non-zero exit from `wt update extra` (cobra.NoArgs)\nstdout: %s\nstderr: %s",
			r.Stdout, r.Stderr)
	}
}

// TestUpdate_AppearsInHelp asserts the new subcommand is visible in `wt --help`.
func TestUpdate_AppearsInHelp(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "--help")
	if r.ExitCode != 0 {
		t.Fatalf("wt --help failed (exit %d)\nstdout: %s\nstderr: %s",
			r.ExitCode, r.Stdout, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "update") {
		t.Fatalf("expected `update` in --help output, got:\n%s", r.Stdout)
	}
}

// TestUpdate_SkipBrewUpdateFlagAccepted asserts that `wt update
// --skip-brew-update` is parsed and accepted by cobra (no unknown-flag error),
// reaching the internal/update.Run code path.
func TestUpdate_SkipBrewUpdateFlagAccepted(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update", "--skip-brew-update")
	if r.ExitCode != 0 {
		t.Fatalf("wt update --skip-brew-update failed (exit %d)\nstdout: %s\nstderr: %s",
			r.ExitCode, r.Stdout, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "was not installed via shll or Homebrew") {
		t.Fatalf("expected dev-build hint in stdout (flag accepted, Run reached), got:\n%s", r.Stdout)
	}
}

// ---------- Toolkit update-standard flag surface (change 32su) ----------

// TestUpdate_HelpContainsBothFlags asserts both flags are registered and
// visible in `wt update --help`. The literal substring `--skip-brew-update`
// is a frozen textual contract from the toolkit update standard: shll
// discovers the flag with a strings.Contains probe on the help text, so this
// assertion mirrors that probe exactly. --no-brew-update stays visible as the
// alias.
func TestUpdate_HelpContainsBothFlags(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update", "--help")
	if r.ExitCode != 0 {
		t.Fatalf("wt update --help failed (exit %d)\nstderr: %s", r.ExitCode, r.Stderr)
	}
	// The exact probe shll runs (strings.Contains on the help text).
	if !strings.Contains(r.Stdout, "--skip-brew-update") {
		t.Fatalf("expected literal `--skip-brew-update` in `wt update --help` (toolkit contract substring), got:\n%s", r.Stdout)
	}
	if !strings.Contains(r.Stdout, "--no-brew-update") {
		t.Fatalf("expected `--no-brew-update` in `wt update --help`, got:\n%s", r.Stdout)
	}
}

// TestUpdate_NoBrewUpdateFlagAccepted asserts `wt update --no-brew-update` is
// parsed and threaded into internal/update.Run.
func TestUpdate_NoBrewUpdateFlagAccepted(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update", "--no-brew-update")
	if r.ExitCode != 0 {
		t.Fatalf("wt update --no-brew-update failed (exit %d)\nstderr: %s", r.ExitCode, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "was not installed via shll or Homebrew") {
		t.Fatalf("expected dev-build hint in stdout (flag accepted, Run reached), got:\n%s", r.Stdout)
	}
	if strings.Contains(r.Stderr, "deprecated") {
		t.Fatalf("new --no-brew-update should not emit a deprecation warning, stderr:\n%s", r.Stderr)
	}
}

// TestUpdate_SkipBrewUpdateNoDeprecationWarning asserts the contract flag is
// accepted WITHOUT any deprecation warning.
func TestUpdate_SkipBrewUpdateNoDeprecationWarning(t *testing.T) {
	repo := createTestRepo(t)
	r := runWt(t, repo, nil, "update", "--skip-brew-update")
	if r.ExitCode != 0 {
		t.Fatalf("wt update --skip-brew-update failed (exit %d)\nstderr: %s", r.ExitCode, r.Stderr)
	}
	if strings.Contains(r.Stderr, "deprecated") {
		t.Fatalf("--skip-brew-update must not emit a deprecation warning (toolkit contract flag), stderr:\n%s", r.Stderr)
	}
}

// ---------- shll delegation end-to-end (U3) ----------

// TestUpdate_DelegatesToShllAndPropagatesExitCode verifies end-to-end via the
// compiled `wt` binary that `wt update` delegates to `shll update wt`, streams
// stdout/stderr cleanly, and propagates `shll`'s exact exit code without
// appending a duplicate cobra/main error line.
func TestUpdate_DelegatesToShllAndPropagatesExitCode(t *testing.T) {
	repo := createTestRepo(t)

	t.Run("success", func(t *testing.T) {
		binDir := t.TempDir()
		fakeShll := filepath.Join(binDir, "shll")
		script := "#!/bin/sh\nprintf 'delegated: %s\\n' \"$*\"\nexit 0\n"
		if err := os.WriteFile(fakeShll, []byte(script), 0755); err != nil {
			t.Fatalf("writing fake shll: %v", err)
		}
		r := runWt(t, repo, []string{
			"WT_TEST_FORCE_SHLL=1",
			"PATH=" + binDir,
		}, "update", "--skip-brew-update")
		if r.ExitCode != 0 {
			t.Fatalf("expected exit 0, got %d\nstdout: %s\nstderr: %s", r.ExitCode, r.Stdout, r.Stderr)
		}
		if got := strings.TrimSpace(r.Stdout); got != "delegated: update wt" {
			t.Errorf("stdout = %q, want %q", got, "delegated: update wt")
		}
		if r.Stderr != "" {
			t.Errorf("expected empty stderr, got: %q", r.Stderr)
		}
	})

	t.Run("non-zero exit code passthrough without duplicate stderr", func(t *testing.T) {
		binDir := t.TempDir()
		fakeShll := filepath.Join(binDir, "shll")
		script := "#!/bin/sh\nprintf 'shll boom\\n' >&2\nexit 3\n"
		if err := os.WriteFile(fakeShll, []byte(script), 0755); err != nil {
			t.Fatalf("writing fake shll: %v", err)
		}
		r := runWt(t, repo, []string{
			"WT_TEST_FORCE_SHLL=1",
			"PATH=" + binDir,
		}, "update")
		if r.ExitCode != 3 {
			t.Fatalf("expected exit 3 (shll passthrough), got %d\nstdout: %s\nstderr: %s", r.ExitCode, r.Stdout, r.Stderr)
		}
		if got := strings.TrimSpace(r.Stderr); got != "shll boom" {
			t.Errorf("stderr = %q, want single line %q (no duplicate wt error)", got, "shll boom")
		}
	})

	t.Run("shll missing on PATH prints single diagnostic and exits 1", func(t *testing.T) {
		r := runWt(t, repo, []string{
			"WT_TEST_FORCE_SHLL=1",
			"PATH=" + t.TempDir(),
		}, "update")
		if r.ExitCode != 1 {
			t.Fatalf("expected exit 1, got %d\nstdout: %s\nstderr: %s", r.ExitCode, r.Stdout, r.Stderr)
		}
		if got := strings.TrimSpace(r.Stderr); got != "wt update: shll not found on PATH." {
			t.Errorf("stderr = %q, want single line %q", got, "wt update: shll not found on PATH.")
		}
	})
}
