package update

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeVersion(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"v0.0.3", "0.0.3"},
		{"0.0.3", "0.0.3"},
		{"", ""},
		{"v", ""},
		{"vvv1.0.0", "vv1.0.0"}, // only one leading "v" is stripped
	}
	for _, c := range cases {
		if got := normalizeVersion(c.in); got != c.want {
			t.Errorf("normalizeVersion(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestClassifyInstallPath(t *testing.T) {
	cases := []struct {
		name     string
		self     string
		real     string
		shllHome string
		want     installKind
	}{
		{
			name: "shll symlink in bin resolving to libexec",
			self: "/home/user/.local/share/shll/bin/wt",
			real: "/home/user/.local/share/shll/libexec/wt/0.5.0/wt",
			want: installShll,
		},
		{
			name: "shll bin path only",
			self: "/home/user/.local/share/shll/bin/wt",
			real: "",
			want: installShll,
		},
		{
			name: "shll libexec path only",
			self: "/usr/local/bin/wt",
			real: "/Users/user/.local/share/shll/libexec/wt/0.5.0/wt",
			want: installShll,
		},
		{
			name:     "custom SHLL_HOME override",
			self:     "/tmp/custom-root/bin/wt",
			real:     "/tmp/custom-root/libexec/wt/0.5.0/wt",
			shllHome: "/tmp/custom-root/",
			want:     installShll,
		},
		{
			name: "homebrew Cellar install",
			self: "/opt/homebrew/bin/wt",
			real: "/opt/homebrew/Cellar/wt/0.5.0/bin/wt",
			want: installBrew,
		},
		{
			name: "dev build in ~/.local/bin",
			self: "/home/user/.local/bin/wt",
			real: "/home/user/.local/bin/wt",
			want: installNone,
		},
		{
			name: "shll takes precedence over Cellar if both somehow match",
			self: "/home/user/.local/share/shll/bin/wt",
			real: "/opt/homebrew/Cellar/wt/0.5.0/bin/wt",
			want: installShll,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifyInstallPath(c.self, c.real, c.shllHome); got != c.want {
				t.Errorf("classifyInstallPath(%q, %q, %q) = %v, want %v",
					c.self, c.real, c.shllHome, got, c.want)
			}
		})
	}
}

// TestRunNonBrewInstall confirms that when the running binary is neither
// shll-managed nor Homebrew-installed, Run prints manual-update guidance to
// `out` and returns nil without invoking shll or brew (even when a fake shll
// is on PATH).
func TestRunNonBrewInstall(t *testing.T) {
	if detectInstallKind() != installNone {
		t.Skip("test binary appears managed by shll or brew; dev-build code path not exercised")
	}

	tmpDir := t.TempDir()
	shllCalled := filepath.Join(tmpDir, "shll.called")
	fakeShll := filepath.Join(tmpDir, "shll")
	if err := os.WriteFile(fakeShll, []byte("#!/bin/sh\necho called > \""+shllCalled+"\"\nexit 1\n"), 0755); err != nil {
		t.Fatalf("writing fake shll: %v", err)
	}
	t.Setenv("PATH", tmpDir)

	var stdout, stderr bytes.Buffer
	if err := Run(false, "v0.0.3", &stdout, &stderr); err != nil {
		t.Fatalf("Run on non-managed install returned err: %v", err)
	}
	if _, err := os.Stat(shllCalled); err == nil {
		t.Fatalf("dev build must NOT invoke shll even when shll is on PATH")
	}
	out := stdout.String()
	for _, want := range []string{
		"v0.0.3 was not installed via shll or Homebrew",
		"https://shll.ai/install",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected stdout to contain %q, got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "brew install sahil87/tap/wt") {
		t.Errorf("dev-build guidance must not carry per-formula brew install line, got:\n%s", out)
	}
	if got := stderr.String(); got != "" {
		t.Errorf("expected empty stderr, got: %q", got)
	}
}

// TestRunDelegatesToShll verifies that a shll-managed binary delegates up to
// `shll update wt`, streams stdout/stderr, ignores `--skip-brew-update` (no-op,
// not forwarded), and propagates non-zero exit codes via *DelegatedExitError.
func TestRunDelegatesToShll(t *testing.T) {
	t.Run("success and skipBrewUpdate is a no-op", func(t *testing.T) {
		tmpDir := t.TempDir()
		argsPath := filepath.Join(tmpDir, "shll.args")
		fakeShll := filepath.Join(tmpDir, "shll")
		script := `#!/bin/sh
printf '%s\n' "$*" > "` + argsPath + `"
printf 'shll stdout line\n'
printf 'shll stderr line\n' >&2
exit 0
`
		if err := os.WriteFile(fakeShll, []byte(script), 0755); err != nil {
			t.Fatalf("writing fake shll: %v", err)
		}
		t.Setenv("PATH", tmpDir)
		t.Setenv("WT_TEST_FORCE_SHLL", "1")

		var stdout, stderr bytes.Buffer
		if err := Run(true, "v0.1.0", &stdout, &stderr); err != nil {
			t.Fatalf("Run(skip=true) with fake shll returned err: %v", err)
		}
		gotArgs, err := os.ReadFile(argsPath)
		if err != nil {
			t.Fatalf("reading shll args log: %v", err)
		}
		if got := strings.TrimSpace(string(gotArgs)); got != "update wt" {
			t.Errorf("shll args = %q, want %q", got, "update wt")
		}
		if !strings.Contains(stdout.String(), "shll stdout line") {
			t.Errorf("expected streamed stdout, got: %q", stdout.String())
		}
		if !strings.Contains(stderr.String(), "shll stderr line") {
			t.Errorf("expected streamed stderr, got: %q", stderr.String())
		}
	})

	t.Run("propagates non-zero exit code via DelegatedExitError", func(t *testing.T) {
		tmpDir := t.TempDir()
		fakeShll := filepath.Join(tmpDir, "shll")
		script := `#!/bin/sh
printf 'upgrade failed\n' >&2
exit 42
`
		if err := os.WriteFile(fakeShll, []byte(script), 0755); err != nil {
			t.Fatalf("writing fake shll: %v", err)
		}
		t.Setenv("PATH", tmpDir)
		t.Setenv("WT_TEST_FORCE_SHLL", "1")

		var stdout, stderr bytes.Buffer
		err := Run(false, "v0.1.0", &stdout, &stderr)
		var delegated *DelegatedExitError
		if !errors.As(err, &delegated) {
			t.Fatalf("expected *DelegatedExitError, got: %T (%v)", err, err)
		}
		if delegated.Code != 42 {
			t.Errorf("DelegatedExitError.Code = %d, want 42", delegated.Code)
		}
		if !strings.Contains(stderr.String(), "upgrade failed") {
			t.Errorf("expected shll stderr streamed through, got: %q", stderr.String())
		}
	})

	t.Run("shll missing on PATH returns ErrShllNotFound", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		t.Setenv("WT_TEST_FORCE_SHLL", "1")

		var stdout, stderr bytes.Buffer
		err := Run(false, "v0.1.0", &stdout, &stderr)
		if !errors.Is(err, ErrShllNotFound) {
			t.Fatalf("expected ErrShllNotFound, got: %v", err)
		}
		if got := strings.TrimSpace(stderr.String()); got != "wt update: shll not found on PATH." {
			t.Errorf("stderr = %q, want %q", got, "wt update: shll not found on PATH.")
		}
	})
}

// TestRunBrewMigratesWhenShllPresent confirms that a Homebrew-installed binary
// (`/Cellar/`) delegates up to `shll update wt` (and never invokes `brew`) when
// `shll` is on PATH, enabling automatic migration off Homebrew.
func TestRunBrewMigratesWhenShllPresent(t *testing.T) {
	tmpDir := t.TempDir()
	shllArgsPath := filepath.Join(tmpDir, "shll.args")
	brewCalledPath := filepath.Join(tmpDir, "brew.called")

	fakeShll := filepath.Join(tmpDir, "shll")
	if err := os.WriteFile(fakeShll, []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" > \""+shllArgsPath+"\"\nexit 0\n"), 0755); err != nil {
		t.Fatalf("writing fake shll: %v", err)
	}
	fakeBrew := filepath.Join(tmpDir, "brew")
	if err := os.WriteFile(fakeBrew, []byte("#!/bin/sh\necho called > \""+brewCalledPath+"\"\nexit 1\n"), 0755); err != nil {
		t.Fatalf("writing fake brew: %v", err)
	}

	t.Setenv("PATH", tmpDir)
	t.Setenv("WT_TEST_FORCE_BREW", "1")

	var stdout, stderr bytes.Buffer
	if err := Run(false, "v0.1.0", &stdout, &stderr); err != nil {
		t.Fatalf("Run on brew+shll returned err: %v", err)
	}
	if _, err := os.Stat(brewCalledPath); err == nil {
		t.Fatalf("brew must NOT be invoked when shll is on PATH")
	}
	gotArgs, err := os.ReadFile(shllArgsPath)
	if err != nil {
		t.Fatalf("reading shll args log: %v", err)
	}
	if got := strings.TrimSpace(string(gotArgs)); got != "update wt" {
		t.Errorf("shll args = %q, want %q", got, "update wt")
	}
}

// TestRunSkipBrewUpdate verifies that in the standalone Homebrew fallback
// (`shll` NOT on PATH, `WT_TEST_FORCE_BREW=1`), skipBrewUpdate gates ONLY the
// `brew update` refresh. PATH is isolated to tmpDir (which contains only the
// fake `brew` script using POSIX sh builtins) so a host-installed `shll` binary
// can never hijack the Homebrew fallback test.
func TestRunSkipBrewUpdate(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "brew.log")
	brewPath := filepath.Join(tmpDir, "brew")

	// Fake brew: uses only POSIX sh builtins so PATH=tmpDir works with zero
	// external commands (and guarantees `shll` is absent from PATH).
	script := `#!/bin/sh
printf '%s\n' "$1" >> "` + logPath + `"
if [ "$1" = "info" ]; then
  printf '%s\n' '{"formulae":[{"versions":{"stable":"9.9.9"}}]}'
fi
exit 0
`
	if err := os.WriteFile(brewPath, []byte(script), 0755); err != nil {
		t.Fatalf("writing fake brew: %v", err)
	}

	t.Setenv("PATH", tmpDir)
	t.Setenv("WT_TEST_FORCE_BREW", "1")

	readLog := func() string {
		b, err := os.ReadFile(logPath)
		if err != nil {
			if os.IsNotExist(err) {
				return ""
			}
			t.Fatalf("reading brew log: %v", err)
		}
		return string(b)
	}

	// Skip case: brew update must NOT run; info + upgrade must run.
	t.Run("skip true omits update but upgrades", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if err := Run(true, "v0.0.0", &stdout, &stderr); err != nil {
			t.Fatalf("Run(skip=true) returned err: %v", err)
		}
		log := readLog()
		if strings.Contains(log, "update") {
			t.Errorf("expected log NOT to contain %q, got:\n%s", "update", log)
		}
		for _, want := range []string{"info", "upgrade"} {
			if !strings.Contains(log, want) {
				t.Errorf("expected log to contain %q, got:\n%s", want, log)
			}
		}
	})

	// Reset the log before the default-path run.
	if err := os.Remove(logPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("resetting brew log: %v", err)
	}

	// Default case: brew update MUST run.
	t.Run("skip false runs update", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if err := Run(false, "v0.0.0", &stdout, &stderr); err != nil {
			t.Fatalf("Run(skip=false) returned err: %v", err)
		}
		log := readLog()
		if !strings.Contains(log, "update") {
			t.Errorf("expected log to contain %q, got:\n%s", "update", log)
		}
	})
}

// ---------- Brew-handling safety (toolkit update standard, change 32su) ----------

// TestBrewBoundsAreGenerous pins the bound constants required by the toolkit
// update standard's brew-handling clause: any bound must be generous (sized
// for a network transfer). The former 30s bounds — and the 120s SIGKILL bound
// on `brew upgrade`, whose constant no longer exists (its removal is a
// compile-time guarantee) — are the regression this test guards against.
func TestBrewBoundsAreGenerous(t *testing.T) {
	if brewUpdateTimeout != 5*time.Minute {
		t.Errorf("brewUpdateTimeout = %v, want 5m (generous bound per the update standard)", brewUpdateTimeout)
	}
	if brewInfoTimeout != 60*time.Second {
		t.Errorf("brewInfoTimeout = %v, want 60s (network-tolerant)", brewInfoTimeout)
	}
	if brewGraceDelay != 10*time.Second {
		t.Errorf("brewGraceDelay = %v, want 10s (SIGTERM unwind grace)", brewGraceDelay)
	}
}

// TestNewBoundedBrewCmd_GracefulSIGTERM proves that a bounded brew call whose
// context expires receives a TRAPPABLE SIGTERM, never the exec.CommandContext
// default SIGKILL. A fake `brew` first on PATH traps TERM, writes a marker
// file from the trap handler, and exits — SIGKILL cannot be trapped, so the
// marker existing is proof the graceful path ran. This is the standard's
// "MUST NOT send SIGKILL to a package-manager subprocess mid-transaction"
// clause, pinned with a short test-injected context (the production bound is
// minutes; the helper takes the timeout from its caller's ctx).
func TestNewBoundedBrewCmd_GracefulSIGTERM(t *testing.T) {
	tmpDir := t.TempDir()
	markerPath := filepath.Join(tmpDir, "sigterm-trapped")
	brewPath := filepath.Join(tmpDir, "brew")

	script := `#!/bin/sh
trap 'echo trapped > "` + markerPath + `"; exit 0' TERM
# Signal readiness, then wait long past the test context's deadline.
echo ready
i=0
while [ $i -lt 100 ]; do
  sleep 0.1
  i=$((i+1))
done
exit 1
`
	if err := os.WriteFile(brewPath, []byte(script), 0755); err != nil {
		t.Fatalf("writing fake brew: %v", err)
	}
	t.Setenv("PATH", tmpDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cmd := newBoundedBrewCmd(ctx, "update", "--quiet")

	start := time.Now()
	_, err := cmd.Output()
	elapsed := time.Since(start)

	// The fake brew exits 0 from its TERM trap after the context expired, so
	// the error (if any) reflects the cancellation, never a kill.
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected nil or context.DeadlineExceeded after graceful TERM, got: %v", err)
	}
	if _, statErr := os.Stat(markerPath); statErr != nil {
		t.Fatalf("marker file missing — fake brew's TERM trap never ran, so the process was not gracefully SIGTERMed (SIGKILL is untrappable): %v", statErr)
	}
	// Sanity: the trap fired promptly (well inside the WaitDelay grace), not
	// after the fake brew's full 10s sleep loop.
	if elapsed > 5*time.Second {
		t.Errorf("bounded command took %v; expected prompt graceful termination", elapsed)
	}
}

func TestIsBrewInstalledReturnsBool(t *testing.T) {
	// Smoke test: the function must not panic on whatever `os.Executable`
	// returns in the test process. The actual return value depends on the
	// environment — in CI it's false; on a developer machine running `go
	// test` from a brew install of go it's still false (the *go* test binary
	// lives under a temp dir, not /Cellar/). We just assert it doesn't crash.
	_ = isBrewInstalled()
}
